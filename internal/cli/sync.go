package cli

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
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
	if state.Replacement != nil {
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
	} else if len(state.Records) == 0 {
		return err
	}
	names := slices.Sorted(maps.Keys(targets))
	if c.name != "" {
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
	status := map[string]workspace.BranchStatus{}
	copies := map[string]workspace.Context{}
	var failed error
	for _, name := range names {
		if preflight {
			if err := providers.CheckProtection(c.Store, active.ID, name); err != nil {
				return err
			}
		}
		record := targets[name]
		if record.Object == "" {
			status[name] = workspace.BranchStatus{State: "not-published"}
			continue
		}
		repo, remote, e := publishedCopy(ctx, c.Store, active, name, record)
		if e != nil {
			status[name] = workspace.BranchStatus{State: "unreachable", Note: "git.server-unreachable"}
			failed = e
			continue
		}
		s, e := repo.SyncBranch(ctx, remote, record.Receipts[0].Basis, c.dry)
		status[name] = s
		if e != nil {
			failed = e
			continue
		}
		if preflight && s.State == "ahead" {
			failed = errors.New("git.sync-required: review local changes with git publish")
		}
		if preflight && s.State == "fetch-required" {
			failed = errors.New("git.sync-required: fetch the published branch with git sync")
		}
		if !c.dry && s.State == "in-sync" {
			copies[name] = repo
		}
	}
	// Check against the final local heads after all selected copies have moved.
	for _, name := range names {
		repo, ok := copies[name]
		if !ok {
			continue
		}
		s := status[name]
		if preflight && c.verb() == "apply" && c.kind != "" && name == api.Blueprint {
			continue
		}
		if err = checkSynced(ctx, c.Store, active, repo, name, &s); err != nil {
			failed = err
		}
		status[name] = s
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
		err = checkCopies(ctx, store, active, map[string]string{name: id}, name, &result)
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
