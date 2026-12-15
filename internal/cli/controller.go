package cli

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) controlled(ctx context.Context, run func(context.Context) error) error {
	if c.Controller == nil || c.path == "validate" && c.dir != "" && c.context == "" {
		return run(ctx)
	}
	switch c.path {
	case "version", "completion", "schema", "explain":
		return run(ctx)
	}
	if os.Geteuid() != 0 {
		return c.elevate(ctx)
	}
	if c.path == "controller install" || c.path == "controller uninstall" || c.path == "controller status" || c.path == "controller check" {
		return run(ctx)
	}
	local, ok := c.Local.(*runner.Ansible)
	if !ok {
		return controller.NotInstalled
	}
	enter := c.Controller.Enter
	if c.path == "controller prepare" || c.path == "catalog artifact delete" || c.path == "catalog addon delete" || c.path == "recovery reconstruct" {
		enter = c.Controller.CatalogMaintenance
	}
	release, err := enter(ctx, local)
	if err != nil {
		return err
	}
	defer release()
	if c.dry || !auditOperation(c.path) {
		return run(ctx)
	}
	if err = c.Controller.Log(ctx, c.path, "started"); err != nil {
		return err
	}
	err = run(ctx)
	outcome := "completed"
	if err != nil {
		outcome = "failed"
	}
	return errors.Join(err, c.Controller.Log(ctx, c.path, outcome))
}

func auditOperation(path string) bool {
	switch path {
	case "controller prepare", "apply", "destroy", "forget", "recovery activate", "secret rotate", "operation resume", "operation replan", "maintenance resume", "maintenance recover", "maintenance cancel", "maintenance replace member", "maintenance replace disk":
		return true
	}
	return strings.HasPrefix(path, "machine ") && path != "machine check"
}

func (c *command) setup(ctx context.Context) error {
	if c.Controller == nil {
		return controller.NotInstalled
	}
	changes, err := c.Controller.Setup(ctx, c.path == "controller uninstall", c.dry, func(plan controller.Changes) error { return c.authorize(plan) })
	if err != nil {
		return err
	}
	c.result = changes
	if changes.Empty() {
		c.result = map[string]string{"message": "Nothing to do."}
	}
	return nil
}

// Schedule from the successful publication's exact blueprint, never from
// unreviewed local edits or a newer server branch.
func (c *command) syncTimers(ctx context.Context, active workspace.Context, state *engine.State) error {
	intervals := map[string]time.Duration{}
	revisions := map[string]map[string]time.Duration{}
	for _, r := range state.Records {
		name, ok := strings.CutPrefix(r.Object, "GitRepository/")
		if !ok || r.Action != "publish" || len(r.Receipts) == 0 {
			continue
		}
		if r.Outcome != "done" {
			return errors.New("git.sync-required: publication unresolved")
		}
		if revisions[r.Commit] == nil {
			files, err := active.Files(ctx, r.Commit)
			if err != nil {
				return err
			}
			pkgs, err := c.Store.Packages()
			if err != nil {
				return err
			}
			b, err := blueprint.Resolve(ctx, files, pkgs)
			if err != nil {
				return err
			}
			revisions[r.Commit] = map[string]time.Duration{}
			for _, o := range b.Objects {
				spec, ok := o.Spec.(*api.GitRepositorySpec)
				if !ok {
					continue
				}
				duration := 10 * time.Minute
				if spec.SyncBack != nil && spec.SyncBack.Interval != "" {
					duration, err = time.ParseDuration(spec.SyncBack.Interval)
					if err != nil {
						return err
					}
				}
				revisions[r.Commit][o.Metadata.Name] = duration
			}
		}
		interval := revisions[r.Commit][name]
		if interval <= 0 {
			return errors.New("git.invalid: missing recorded interval")
		}
		intervals[name] = interval
	}
	return c.Controller.SyncTimers(ctx, active.Name, intervals)
}
