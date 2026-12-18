package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/term"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/parallel"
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
			if m, ok := o.Spec.(*api.MachineSpec); ok && slices.Contains(names, o.Metadata.Name) && (m.OS.Provided == nil || m.Access == nil || m.Access.SSH == nil) {
				return fmt.Errorf("access.not-applicable: Machine/%s must be a provided machine with SSH access", o.Metadata.Name)
			}
		}
		hosts, err := providers.SessionHosts(active, b, names, "", nil)
		if err != nil {
			return err
		}
		var key []byte
		if c.sshID != "" {
			key, err = c.readSSHKey(ctx)
			if err != nil {
				return err
			}
			defer clear(key)
			if _, err = ssh.ParsePrivateKey(key); err != nil {
				return diagnostics.ErrAccessNotReady.Detail("--ssh-id-file must contain a valid unencrypted SSH private key.")
			}
		}
		rows := make([]map[string]any, len(names))
		tasks := make([]parallel.Task, len(names))
		for i, name := range names {
			login := hosts[name]
			fingerprint := login.HostKey.Fingerprint()
			tasks[i].Exclude(fingerprint)
			rows[i] = map[string]any{"machine": name, "account": login.User, "sudo": login.Sudo, "hostFingerprint": fingerprint}
		}
		review := map[string]any{"machines": rows}
		if len(rows) == 1 {
			review = rows[0]
		}
		review["existingAccount"] = c.sshUser
		review["sshAuthentication"] = "lifecycle key"
		if c.sshID != "" {
			review["sshAuthentication"] = "supplied key"
		} else if c.askPassword {
			review["sshAuthentication"] = "password"
		}
		if c.sshUser != "root" {
			review["administratorSudo"] = "non-interactive"
			if c.askSudoPassword {
				review["administratorSudo"] = "prompt for password"
				if c.askPassword {
					review["administratorSudo"] = "prompt (Enter reuses SSH password)"
				}
			}
		}
		if err = c.authorize(review); err != nil || c.dry {
			return err
		}
		progress := c.progress(len(names))
		failures := make([]error, len(names))
		pending := make([]bool, len(names))
		err = parallel.Run(ctx, tasks, parallel.Independent, func(ctx context.Context, i int) error {
			name := names[i]
			login := hosts[name]
			step, done := progress.begin(ctx, i, "Check login", name, false)
			start := time.Now()
			check := login.Check(step)
			rows[i]["checkMs"] = time.Since(start).Milliseconds()
			switch {
			case check == nil:
				rows[i]["alreadyReady"] = true
				rows[i]["verified"] = true
			case errors.Is(check, diagnostics.ErrSSHLogin), errors.Is(check, diagnostics.ErrSSHPrivilege):
				pending[i] = true
			default:
				failures[i] = c.enrollmentFailure(name, login.User, check, false)
				rows[i]["verified"] = false
			}
			done(failures[i] == nil)
			return nil
		})
		if err != nil {
			c.finished = true
			return err
		}
		if slices.Contains(pending, true) {
			var targets []string
			positions := make([]int, len(names))
			for i, needsAccess := range pending {
				if needsAccess {
					positions[i] = 2 * len(targets)
					targets = append(targets, names[i])
				}
			}
			progress = c.progress(2 * len(targets))
			if c.output == "text" && len(names) > 1 {
				fmt.Fprintln(c.Out, "\n  Administrator access required for "+plain(strings.Join(targets, ", ")))
			}
			err = c.withEnrollmentCredentials(ctx, func(run enroller, credentials runner.EnrollmentCredentials) error {
				return parallel.Run(ctx, tasks, parallel.Independent, func(ctx context.Context, i int) error {
					if !pending[i] {
						return nil
					}
					name := names[i]
					failures[i] = c.enrollHost(ctx, run, name, hosts[name], key, credentials, progress, positions[i], rows[i])
					rows[i]["verified"] = failures[i] == nil
					return nil
				})
			})
			if err != nil {
				c.finished = true
				return err
			}
		}
		var issues diagnosticBatch
		for i, failure := range failures {
			if failure == nil {
				continue
			}
			c.finished = true
			issues = append(issues, diagnostic{Code: "access.enroll-failed", Class: "failed", Message: failure.Error(), Details: map[string]any{"machine": names[i]}})
		}
		if len(issues) > 0 {
			return issues
		}
		return nil
	})
}

func (c *command) withEnrollmentCredentials(ctx context.Context, action func(enroller, runner.EnrollmentCredentials) error) error {
	var err error
	run, ok := c.Local.(enroller)
	if !ok {
		return diagnostics.ErrAccessNotReady.Detail("the controller runtime cannot enroll machines. Check the controller installation.")
	}
	prompt := func(label string) ([]byte, error) { return c.hiddenPrompt(ctx, label) }
	var credentials runner.EnrollmentCredentials
	if c.askPassword {
		credentials.SSHPassword, err = enrollmentPassword("SSH password", prompt)
		if err != nil {
			return err
		}
		defer clear(credentials.SSHPassword)
	}
	if c.askSudoPassword {
		credentials.SudoPassword, err = sudoPassword(credentials.SSHPassword, prompt)
		if err != nil {
			return err
		}
		defer clear(credentials.SudoPassword)
	}
	return action(run, credentials)
}

func (c *command) enrollHost(ctx context.Context, run enroller, name string, login runner.SSH, key []byte, credentials runner.EnrollmentCredentials, progress *liveProgress, i int, row map[string]any) error {
	existing := login
	existing.User = c.sshUser
	existing.Sudo = existing.User != "root"
	if c.askPassword {
		existing.PrivateKey = nil
	} else if key != nil {
		existing.PrivateKey = func() ([]byte, error) { return key, nil }
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	step, done := progress.begin(ctx, i, "Set up login", name, false)
	start := time.Now()
	err := run.Enroll(step, existing, login, credentials)
	row["setupMs"] = time.Since(start).Milliseconds()
	done(err == nil)
	if err != nil {
		return c.enrollmentFailure(name, existing.User, err, false)
	}
	step, done = progress.begin(ctx, i+1, "Verify login", name, false)
	start = time.Now()
	err = login.Check(step)
	row["verifyMs"] = time.Since(start).Milliseconds()
	done(err == nil)
	if err != nil {
		return c.enrollmentFailure(name, login.User, err, true)
	}
	return nil
}

func sudoPassword(sshPassword []byte, prompt func(string) ([]byte, error)) ([]byte, error) {
	if len(sshPassword) == 0 {
		return enrollmentPassword("SUDO password", prompt)
	}
	value, err := prompt("SUDO password [if empty, ssh password will be reused]")
	if err != nil {
		return nil, err
	}
	if len(value) == 0 {
		return sshPassword, nil
	}
	return value, nil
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

func (c *command) hiddenPrompt(ctx context.Context, label string) ([]byte, error) {
	if err := c.refuseLoggedInput(ctx, "what is typed at the "+label+" prompt"); err != nil {
		return nil, err
	}
	if !c.terminal() {
		return nil, invalid("a terminal is required for hidden prompts")
	}
	fmt.Fprintf(c.Err, "  %s: ", label)
	value, err := term.ReadPassword(int(c.In.(*os.File).Fd()))
	fmt.Fprintln(c.Err)
	if err != nil {
		clear(value)
		return nil, errors.New("cli.not-confirmed: could not read the hidden prompt. Retry in an interactive terminal")
	}
	if len(value) > 1024 {
		clear(value)
		return nil, invalid("prompt input exceeds 1024 bytes")
	}
	return value, nil
}

// Only fixed failure descriptions cross the adapter boundary.
func (c *command) enrollmentFailure(name, user string, err error, verify bool) error {
	message := "The enrollment playbook did not return a verified result. Check the controller runtime and the existing administrator's access."
	switch {
	case errors.Is(err, diagnostics.ErrAccessNotReady) && !verify:
		message = "The lifecycle check returned an unexpected identity. Verify the login and remote shell before setup."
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
		message = "SSH and administrator access succeeded. Staging or account lookup failed before account changes. Check remote temporary directory permissions, /usr/bin/python3 and getent passwd."
		if user != "root" {
			message += " The administrator must be able to create a private directory under /var/tmp."
		}
	case errors.Is(err, runner.ErrEnrollmentProof):
		message = "The final administrator identity check failed. Verify Python and sudo access before retrying enrollment."
	case errors.Is(err, runner.ErrEnrollmentAccount):
		message = "Could not create or resolve the lifecycle account. Verify account lookup and user administration rights."
	case errors.Is(err, runner.ErrEnrollmentIdentity):
		message = "Could not run the key installer as the lifecycle account. Check its canonical name, UID and dedicated home (named after the user under /home, or /root for root)."
	case errors.Is(err, runner.ErrEnrollmentHome):
		message = "Cannot safely open the lifecycle home. Verify it exists, belongs to the lifecycle account, is not a link and denies group and other writes."
	case errors.Is(err, runner.ErrEnrollmentDirectory):
		message = "Cannot create or open .ssh in the lifecycle home. Verify owner access, directory ownership, permissions and SELinux policy."
	case errors.Is(err, runner.ErrEnrollmentRestrictions):
		message = "The lifecycle key already has restrictions in authorized_keys. Review those restrictions or select a different lifecycle key."
	case errors.Is(err, runner.ErrEnrollmentKey):
		message = "Cannot safely update authorized_keys. Check file ownership, links, permissions, size (maximum 4 MiB) and write access to .ssh."
	case errors.Is(err, runner.ErrEnrollmentRule):
		message = "Could not install the lifecycle sudo rule. Check visudo and the sudoers include directory."
	}
	return fmt.Errorf("access.enroll-failed: Machine/%s (account %s) — %s", name, user, message)
}
