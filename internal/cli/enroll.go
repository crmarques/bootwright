package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/term"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type enroller interface {
	Enroll(context.Context, runner.SSH, runner.SSH, runner.EnrollmentCredentials) error
}

func (c *command) enroll(ctx context.Context) error {
	return c.changeLogin(ctx, func(active workspace.Context, b *blueprint.Admission, names []string) error {
		for _, o := range b.Objects {
			if m, ok := o.Spec.(*api.MachineSpec); ok && o.Metadata.Name == c.name && (m.OS.Provided == nil || m.Access == nil || m.Access.SSH == nil) {
				return fmt.Errorf("access.not-applicable: select a provided SSH machine")
			}
		}
		hosts, err := providers.SessionHosts(active, b, names, "", nil)
		if err != nil {
			return err
		}
		login := hosts[c.name]
		existing := login
		existing.User = c.sshUser
		existing.Sudo = existing.User != "root"
		if c.sshID != "" {
			key, err := c.readSSHKey(ctx)
			if err != nil {
				return err
			}
			defer clear(key)
			if _, err = ssh.ParsePrivateKey(key); err != nil {
				return errors.New("access.not-ready: --ssh-id-file must contain a valid unencrypted SSH private key.")
			}
			existing.PrivateKey = func() ([]byte, error) { return key, nil }
		}
		review := map[string]any{"machine": c.name, "account": login.User, "sudo": login.Sudo, "existingAccount": existing.User, "hostFingerprint": login.HostKey.Fingerprint()}
		review["sshAuthentication"] = "lifecycle key"
		if c.sshID != "" {
			review["sshAuthentication"] = "supplied key"
		} else if c.askPassword {
			review["sshAuthentication"] = "password"
		}
		if existing.Sudo {
			review["administratorSudo"] = "non-interactive"
			if c.askSudoPassword {
				review["administratorSudo"] = "prompt for password"
				if c.askPassword {
					review["administratorSudo"] = "ask whether to reuse the SSH password"
				}
			}
		}
		if err = c.authorize(review); err != nil || c.dry {
			return err
		}
		run, ok := c.Local.(enroller)
		if !ok {
			return errors.New("access.not-ready: the controller runtime cannot enroll machines. Check the controller installation.")
		}
		var credentials runner.EnrollmentCredentials
		if c.askPassword {
			credentials.SSHPassword, err = enrollmentPassword("SSH password", c.enrollmentPrompt)
			if err != nil {
				return err
			}
			defer clear(credentials.SSHPassword)
			existing.PrivateKey = nil
		}
		if c.askSudoPassword {
			credentials.SudoPassword, err = sudoPassword(credentials.SSHPassword, c.enrollmentPrompt)
			if err != nil {
				return err
			}
			defer clear(credentials.SudoPassword)
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if err = run.Enroll(ctx, existing, login, credentials); err != nil {
			c.finished = true
			return c.enrollmentFailure(c.name, existing.User, err, false)
		}
		if err = login.Check(ctx); err != nil {
			c.finished = true
			return c.enrollmentFailure(c.name, login.User, err, true)
		}
		review["verified"] = true
		return nil
	})
}

func sudoPassword(sshPassword []byte, prompt func(string) ([]byte, error)) ([]byte, error) {
	if len(sshPassword) > 0 {
		// Keep input hidden in case the operator starts typing a password here.
		reply, err := prompt("Reuse the SSH password for sudo? [y/N, input hidden]")
		if err != nil {
			return nil, err
		}
		defer clear(reply)
		reply = bytes.TrimSpace(reply)
		switch {
		case bytes.EqualFold(reply, []byte("yes")), bytes.EqualFold(reply, []byte("y")):
			return sshPassword, nil
		case len(reply) == 0, bytes.EqualFold(reply, []byte("no")), bytes.EqualFold(reply, []byte("n")):
		default:
			return nil, invalid("answer yes or no to the sudo password reuse question")
		}
	}
	return enrollmentPassword("Sudo password", prompt)
}

func enrollmentPassword(label string, prompt func(string) ([]byte, error)) ([]byte, error) {
	value, err := prompt(label)
	if err != nil {
		return nil, err
	}
	if len(value) == 0 {
		return nil, fmt.Errorf("cli.not-confirmed: %s was empty. Enrollment stopped before connecting", label)
	}
	return value, nil
}

func (c *command) enrollmentPrompt(label string) ([]byte, error) {
	if !c.terminal() {
		return nil, invalid("a terminal is required for enrollment password prompts")
	}
	fmt.Fprintf(c.Err, "  %s: ", label)
	value, err := term.ReadPassword(int(c.In.(*os.File).Fd()))
	fmt.Fprintln(c.Err)
	if err != nil {
		clear(value)
		return nil, errors.New("cli.not-confirmed: could not read the enrollment prompt. Retry in an interactive terminal")
	}
	if len(value) > 1024 {
		clear(value)
		return nil, invalid("enrollment input exceeds 1024 bytes")
	}
	return value, nil
}

// Only fixed failure descriptions cross the adapter boundary.
func (c *command) enrollmentFailure(name, user string, err error, verify bool) error {
	message := "The enrollment playbook did not return a verified result. Check the controller runtime and the existing administrator's access."
	switch {
	case errors.Is(err, runner.Untrusted):
		message = "SSH host identity could not be verified. Confirm the host key independently before retrying."
	case errors.Is(err, diagnostics.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		message = "Enrollment timed out. Verify connectivity and check the account before retrying."
	case verify:
		message = "Setup completed but the lifecycle login failed. Check the authorized key and SSH policy."
		if errors.Is(err, diagnostics.ErrSSHPrivilege) {
			message = "Setup completed but the lifecycle login did not prove root access. Verify passwordless sudo for the lifecycle account."
		}
	case errors.Is(err, runner.ErrEnrollmentSSH):
		message = "SSH could not connect as the existing account. Check the address, trusted host key and credentials. Use --ssh-user to select a different administrator."
	case errors.Is(err, runner.ErrEnrollmentAdmin):
		message = "SSH connected, but the administrator privilege command failed. In the same SSH account, verify that sudo -H -u root /bin/sh -c '/usr/bin/id -u' returns 0."
		if user == "root" {
			message = "SSH connected as root but could not run /usr/bin/id. Check remote shell restrictions."
		} else if !c.askSudoPassword {
			message += " If sudo requires a password, add --sudo-ask-password."
		}
	case errors.Is(err, runner.ErrEnrollmentUID):
		message = "The administrator command ran but did not prove effective UID 0. Verify the sudo target user and remote shell. No account changes were attempted."
	case errors.Is(err, runner.ErrEnrollmentLookup):
		message = "Administrator access succeeded, but the account lookup failed. Check /usr/bin/python3, getent passwd and remote temporary directory permissions."
	case errors.Is(err, runner.ErrEnrollmentProof):
		message = "The final administrator identity check failed. Verify Python and sudo access before retrying enrollment."
	case errors.Is(err, runner.ErrEnrollmentAccount):
		message = "Could not create or resolve the lifecycle account. Verify account lookup and user administration rights."
	case errors.Is(err, runner.ErrEnrollmentKey):
		message = "Could not install the lifecycle key. Check the account's home, SSH file ownership and permission to run as that user."
	case errors.Is(err, runner.ErrEnrollmentRule):
		message = "Could not install the lifecycle sudo rule. Check visudo and the sudoers include directory."
	}
	return fmt.Errorf("access.enroll-failed: Machine/%s (account %s) — %s", name, user, message)
}
