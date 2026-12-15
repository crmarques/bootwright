package cli

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/term"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type enroller interface {
	Enroll(context.Context, runner.SSH, runner.SSH, []byte) error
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
		if err = c.authorize(review); err != nil || c.dry {
			return err
		}
		run, ok := c.Local.(enroller)
		if !ok {
			return runner.InvalidAccess
		}
		var password []byte
		if c.askPassword {
			if !c.terminal() {
				return invalid("a terminal is required for --ssh-ask-password")
			}
			fmt.Fprint(c.Err, "  SSH password: ")
			password, err = term.ReadPassword(int(c.In.(*os.File).Fd()))
			fmt.Fprintln(c.Err)
			defer clear(password)
			if err != nil || len(password) == 0 || len(password) > 1024 {
				return runner.InvalidAccess
			}
			existing.PrivateKey = nil
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if err = run.Enroll(ctx, existing, login, password); err != nil || login.Check(ctx) != nil {
			c.finished = true
			return runner.EnrollFailed
		}
		review["verified"] = true
		return nil
	})
}
