package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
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
	if strings.Contains(c.name, ",") || c.askPassword && c.sshID != "" {
		return invalid("select one machine and a single authentication method")
	}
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
		existing.User = cmp.Or(c.sshUser, login.User)
		existing.Sudo = existing.User != "root"
		if c.askSudoPassword && !existing.Sudo {
			return invalid("--sudo-ask-password requires a non-root existing account")
		}
		if c.sshID != "" {
			key, err := c.Reader.ReadPrivate(ctx, c.sshID)
			if err != nil {
				return runner.InvalidAccess
			}
			defer clear(key)
			if _, err = ssh.ParsePrivateKey(key); err != nil {
				return runner.InvalidAccess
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
			}
		}
		if err = c.authorize(review); err != nil || c.dry {
			return err
		}
		run, ok := c.Local.(enroller)
		if !ok {
			return runner.InvalidAccess
		}
		var credentials runner.EnrollmentCredentials
		if c.askPassword {
			credentials.SSHPassword, err = c.enrollmentPassword("SSH")
			if err != nil {
				return err
			}
			defer clear(credentials.SSHPassword)
			existing.PrivateKey = nil
		}
		if c.askSudoPassword {
			credentials.SudoPassword, err = c.enrollmentPassword("Sudo")
			if err != nil {
				return err
			}
			defer clear(credentials.SudoPassword)
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if err = run.Enroll(ctx, existing, login, credentials); err != nil {
			c.finished = true
			return enrollmentFailure(c.name, existing.User, err, false)
		}
		if err = login.Check(ctx); err != nil {
			c.finished = true
			return enrollmentFailure(c.name, login.User, err, true)
		}
		review["verified"] = true
		return nil
	})
}

func (c *command) enrollmentPassword(label string) ([]byte, error) {
	if !c.terminal() {
		return nil, invalid("a terminal is required for enrollment password prompts")
	}
	fmt.Fprintf(c.Err, "  %s password: ", label)
	value, err := term.ReadPassword(int(c.In.(*os.File).Fd()))
	fmt.Fprintln(c.Err)
	if err != nil || len(value) == 0 || len(value) > 1024 {
		clear(value)
		return nil, runner.InvalidAccess
	}
	return value, nil
}

// Only fixed failure descriptions cross the adapter boundary.
func enrollmentFailure(name, user string, err error, verify bool) error {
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
		message = "SSH could not connect as the existing account. Check the address, trusted host key and credentials. Use --ssh-user with --ssh-id-file or --ssh-ask-password for an existing administrator."
	case errors.Is(err, runner.ErrEnrollmentAdmin):
		message = "The existing account could not run the administration check. Verify Python and sudo rights. If sudo requires a password, add --sudo-ask-password."
	case errors.Is(err, runner.ErrEnrollmentAccount):
		message = "Could not create or resolve the lifecycle account. Verify account lookup and user administration rights."
	case errors.Is(err, runner.ErrEnrollmentKey):
		message = "Could not install the lifecycle key. Check the account's home, SSH file ownership and permission to run as that user."
	case errors.Is(err, runner.ErrEnrollmentRule):
		message = "Could not install the lifecycle sudo rule. Check visudo and the sudoers include directory."
	}
	return fmt.Errorf("access.enroll-failed: Machine/%s (account %s) — %s", name, user, message)
}
