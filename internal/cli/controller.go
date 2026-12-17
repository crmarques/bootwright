package cli

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/controller/ambientroute"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) controlled(ctx context.Context, run func(context.Context) error) error {
	rule := policyFor(c.path)
	if c.Controller == nil || rule.local(c) {
		return run(ctx)
	}
	if os.Geteuid() != 0 {
		return c.elevate(ctx)
	}
	if rule.entry == entryRoot {
		return run(ctx)
	}
	local, ok := c.Local.(controller.Runtime)
	if !ok {
		return controller.NotInstalled
	}
	enter := c.Controller.Enter
	if rule.maintenance {
		enter = c.Controller.CatalogMaintenance
	}
	release, err := enter(ctx, local)
	if err != nil {
		return err
	}
	if rule.lockAfterConfirm {
		release()
		c.enterWrite = func(ctx context.Context) (func(error) error, error) {
			release, err := enter(ctx, local)
			if err != nil {
				return nil, err
			}
			if err = c.Controller.Log(ctx, c.path, "started"); err != nil {
				release()
				return nil, err
			}
			return func(err error) error {
				defer release()
				outcome := "completed"
				if err != nil {
					outcome = "failed"
				}
				return errors.Join(err, c.Controller.Log(ctx, c.path, outcome))
			}, nil
		}
		return run(ctx)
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

func (c *command) setup(ctx context.Context) error {
	if c.Controller == nil {
		return controller.NotInstalled
	}
	route, err := c.ambientRoute()
	if err != nil {
		return err
	}
	ctx = ambientroute.WithContext(ctx, route)
	setup := func(ctx context.Context, dry bool, approve func(controller.Changes) error) (controller.Changes, error) {
		return c.Controller.Setup(ctx, c.path == "controller uninstall", dry, approve)
	}
	approve := func(plan controller.Changes) error { return c.authorize(plan) }
	if c.discardUnreadable {
		if !c.dry && !c.terminal() {
			return errors.New("cli.not-confirmed: controller uninstall --discard-unreadable requires an attended terminal")
		}
		setup = c.Controller.DiscardUnreadable
		approve = func(plan controller.Changes) error {
			effects := []map[string]any{{"class": "data-loss", "object": "controller", "discard": plan.Discard}}
			return c.sensitive("controller", c.path, nil, nil, effects, map[string]any{"changes": plan})
		}
	}
	changes, err := setup(ctx, c.dry, approve)
	if err != nil {
		return err
	}
	if c.discardUnreadable && c.dry && !changes.Empty() {
		return approve(changes)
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
