package cli

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) syncRepositories(ctx context.Context) error {
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = active.Name
	state, err := active.Records()
	if err != nil {
		return err
	}
	if state.OpenIntents().HasReplacement() {
		return pendingReplacement
	}
	targets := map[string]engine.Record{api.Blueprint: {}}
	for _, record := range state.Records {
		if name, ok := strings.CutPrefix(record.Object, "GitRepository/"); ok && record.Action == "publish" {
			targets[name] = record
		}
	}
	// A malformed fetched blueprint must not prevent fetching its repair.
	b, _, err := c.load(ctx)
	if err == nil {
		for _, o := range b.Objects {
			if o.Kind == api.GitRepository {
				if _, known := targets[o.Metadata.Name]; !known {
					targets[o.Metadata.Name] = engine.Record{}
				}
			}
		}
	} else if c.selector != "" || len(state.Records) == 0 {
		return err
	}
	names := slices.Sorted(maps.Keys(targets))
	if c.selector != "" {
		names, err = labelNames(b.Objects, api.GitRepository, c.selector, false)
		if err != nil {
			return err
		}
	} else if c.name != "" {
		names = strings.Split(c.name, ",")
		seen := map[string]bool{}
		for _, name := range names {
			if _, ok := targets[name]; !ok || seen[name] {
				return invalid("unknown or repeated repository")
			}
			seen[name] = true
		}
	}
	if point, err := active.Recovery(); err != nil {
		return err
	} else if point != nil {
		return errors.New("state.recovery-required")
	}
	if err = c.authorize(map[string]any{"fastForward": names}); err != nil {
		return err
	}
	return c.fetchCopies(ctx, active, names, targets, false)
}

func (c *command) syncBefore(ctx context.Context, active workspace.Context, state *engine.State) error {
	targets := map[string]engine.Record{}
	for _, r := range state.Records {
		if name, ok := strings.CutPrefix(r.Object, "GitRepository/"); ok && r.Action == "publish" && len(r.Receipts) > 0 {
			targets[name] = r
		}
	}
	if len(targets) == 0 {
		return nil
	}
	if c.verb() == "apply" && c.kind != "" {
		// Refresh the authority before resolving scope. Recompute dependencies
		// against the resulting blueprint, never the previous routing table.
		if _, ok := targets[api.Blueprint]; ok {
			if err := c.fetchCopies(ctx, active, []string{api.Blueprint}, targets, true); err != nil {
				return err
			}
			delete(targets, api.Blueprint)
		}
		b, head, scope, err := c.selected(ctx)
		if err != nil {
			return err
		}
		p, err := plan.Build(b, scope, c.bindings)
		if err != nil {
			return err
		}
		pins, err := active.Pins(ctx, b.Objects, p, head)
		if err != nil {
			return err
		}
		for name := range targets {
			if _, ok := pins[name]; !ok {
				delete(targets, name)
			}
		}
	}
	if len(targets) == 0 {
		return nil
	}
	return c.fetchCopies(ctx, active, slices.Sorted(maps.Keys(targets)), targets, true)
}

func (c *command) fetchCopies(ctx context.Context, active workspace.Context, names []string, targets map[string]engine.Record, preflight bool) error {
	release, err := active.EditCopy()
	if err != nil {
		return err
	}
	defer release()
	if err = active.RequireActive(); err != nil {
		return err
	}
	if preflight {
		for _, name := range names {
			if err := providers.CheckProtection(c.Store, active.ID, name); err != nil {
				return err
			}
		}
	}
	rows := make([]workspace.BranchStatus, len(names))
	copies := make([]workspace.Context, len(names))
	failed := parallel.Each(ctx, len(names), func(ctx context.Context, i int) error {
		name := names[i]
		record := targets[name]
		if record.Object == "" {
			rows[i] = workspace.BranchStatus{State: "not-published"}
			return nil
		}
		repo, remote, err := publishedCopy(ctx, c.Store, active, name, record)
		if err != nil {
			rows[i] = workspace.BranchStatus{State: "unreachable", Note: "git.server-unreachable"}
			return err
		}
		s, err := repo.SyncBranch(ctx, remote, record.Receipts[0].Basis, c.dry)
		rows[i] = s
		if err != nil {
			return err
		}
		if preflight && s.State == "ahead" {
			return errors.New("git.sync-required: review local changes with git publish")
		}
		if preflight && s.State == "behind" {
			return errors.New("git.sync-required: fetch the published branch with git sync")
		}
		if !c.dry && s.State == "in-sync" {
			copies[i] = repo
		}
		return nil
	})
	// Compatibility depends on the final heads of all selected copies.
	checked := parallel.Each(ctx, len(names), func(ctx context.Context, i int) error {
		name := names[i]
		if copies[i].ID == "" || preflight && c.verb() == "apply" && c.kind != "" && name == api.Blueprint {
			return nil
		}
		return checkSynced(ctx, c.Store, active, copies[i], name, &rows[i])
	})
	if failed == nil {
		failed = checked
	}
	status := map[string]workspace.BranchStatus{}
	for i, name := range names {
		status[name] = rows[i]
	}
	if preflight && failed == nil {
		return nil
	}
	c.result = map[string]any{"repositories": status}
	c.finished = failed != nil
	return failed
}

func publishedCopy(ctx context.Context, store workspace.Store, active workspace.Context, name string, r engine.Record) (workspace.Context, workspace.HTTPSRemote, error) {
	remote, err := providers.PublishedReader(ctx, store, active, r)
	if err != nil || name == api.Blueprint {
		return active, remote, err
	}
	layer, exists, err := active.Layer(ctx, name, remote.Branch)
	if err == nil && !exists {
		err = workspace.Diverged
	}
	return layer, remote, err
}

func checkSynced(ctx context.Context, store workspace.Store, active, repo workspace.Context, name string, s *workspace.BranchStatus) error {
	if !active.CompatibilityCurrent(ctx, name, *s) {
		s.Compatible = ""
		s.Checked = nil
	}
	start := s.Compatible
	if name == api.Blueprint {
		start = s.CheckedThrough
	}
	history, err := repo.CommitsSince(ctx, start, s.Head)
	if err != nil {
		return err
	}
	if len(history) == 0 {
		history = []string{s.Head}
	}
	var problem error
	for _, id := range history {
		if err = ctx.Err(); err != nil {
			return err
		}
		var result copyCheck
		err = checkCopies(ctx, store, active, map[string]string{name: id}, name, "", &result)
		// The plan-level check for a rebuild is separate from whole and contract.
		findings := result.Checks.Failures
		if err != nil && len(findings) == 0 {
			problem = errors.New("compatibility.commit-not-compatible: " + name + " " + id + " whole")
			continue
		}
		invalid := false
		for _, f := range findings {
			if f.Level == "plan" {
				continue
			}
			problem = errors.New("compatibility.commit-not-compatible: " + name + " " + id + " " + f.Level + " " + f.Step + " " + f.Reason)
			invalid = true
			break
		}
		if !invalid && name != api.Blueprint {
			s.Compatible = id
			s.Checked = result.Commits
		}
	}
	if name == api.Blueprint {
		s.CheckedThrough = s.Head
	}
	if problem != nil {
		s.Note = problem.Error()
	}
	if name != api.Blueprint {
		if err = repo.MarkCompatible(ctx, name, *s); err != nil {
			return err
		}
	}
	if err = repo.SaveSyncStatus(*s); err != nil {
		return err
	}
	return problem
}
