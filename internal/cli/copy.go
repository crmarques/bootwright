package cli

import (
	"context"
	"errors"
	"path"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) changeLogin(ctx context.Context, action func(workspace.Context, *blueprint.Admission, []string) error) error {
	if c.name == "" || c.sshUser != "" && !sessionUser.MatchString(c.sshUser) {
		return invalid("check --name and --ssh-user")
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = active.Name
	unlock, err := active.Maintenance()
	if err != nil {
		return errors.New("safety.object-busy")
	}
	defer unlock()
	if p, err := active.Recovery(); err != nil {
		return err
	} else if p != nil {
		return errors.New("state.recovery-required")
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	if state.Last != nil && !state.Last.Complete {
		return errors.New("apply.pending-object")
	}
	c.kind = string(api.Machine)
	b, _, scope, err := c.selected(ctx)
	if err != nil {
		return err
	}
	return action(active, b, scope.Names)
}

func (c *command) copyFiles(ctx context.Context) error {
	if c.source == "" || !path.IsAbs(c.destination) || path.Clean(c.destination) != c.destination || c.destination == "/" {
		return invalid("supply --from and an absolute file or directory path with --to")
	}
	return c.changeLogin(ctx, func(active workspace.Context, b *blueprint.Admission, names []string) error {
		dirs, files, err := c.Reader.CopySource(ctx, c.source)
		if err != nil {
			return runner.CopyRefused
		}
		var key []byte
		if c.sshID != "" {
			key, err = c.Reader.ReadPrivate(ctx, c.sshID)
			if err != nil || len(key) == 0 {
				return runner.InvalidAccess
			}
		}
		hosts, err := providers.SessionHosts(active, b, names, c.sshUser, key)
		if err != nil {
			return err
		}
		job := runner.Copy{Destination: c.destination, Directories: dirs, Files: files, Overwrite: c.overwrite}
		preview := map[string]any{"from": c.source, "to": c.destination, "machines": names, "files": len(files), "directories": len(dirs), "overwrite": c.overwrite}
		if err = c.authorize(preview); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		result, err := job.Transfer(ctx, hosts, names, c.dry)
		if !c.dry && len(result) > 0 {
			c.result = result
			c.finished = err != nil
		}
		return err
	})
}
