package cli

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

var serverRequired = errors.New("git.server-required")

func onlineError(err error) error {
	if errors.Is(err, workspace.RemoteUnavailable) {
		return serverRequired
	}
	return err
}

func (c *command) updatePublished(ctx context.Context, active workspace.Context, record engine.Record, files []desiredstate.SourceFile) error {
	reader, err := providers.PublishedReader(ctx, c.Store, active, record)
	if err != nil {
		return onlineError(err)
	}
	proposal, err := active.ProposeBlueprint(ctx, reader, record.Receipts[0].Basis, files, c.message)
	if err != nil {
		return onlineError(err)
	}
	defer proposal.Close()
	if err = c.checkFolderBase(ctx, active, proposal, files); err != nil {
		return err
	}
	before, err := proposal.View.Files(ctx, proposal.Base)
	if err != nil {
		return err
	}
	if err = c.publishCopies(ctx, active, proposal, compare(before, files)); err != nil || c.dry || proposal.Target == proposal.Base {
		return err
	}
	return active.SaveFolderBase(c.dir, proposal.Target)
}

func (c *command) checkFolderBase(ctx context.Context, active workspace.Context, proposal *workspace.BlueprintProposal, files []desiredstate.SourceFile) error {
	base := c.base
	if base != "" {
		id, err := proposal.View.ResolveAncestor(ctx, base, proposal.Base)
		if err != nil {
			return invalid("--base must name an ancestor of the synced head")
		}
		base = id
	} else {
		recorded, err := active.FolderBase(c.dir)
		if err != nil {
			return err
		}
		if recorded == "" {
			return errors.New("state.base-moved: no base is recorded for this folder; name the commit the folder was made from with --base")
		}
		base = recorded
	}
	moved, err := proposal.View.MovedPaths(ctx, base, proposal.Base, files)
	if errors.Is(err, workspace.NotAncestor) {
		return errors.New("state.base-moved: the recorded folder base is not an ancestor of the synced head")
	}
	if err != nil {
		return err
	}
	if len(moved) > 0 {
		return errors.New("state.base-moved: changed after the folder's base: " + strings.Join(moved, ", "))
	}
	return nil
}

func (c *command) publishRepositories(ctx context.Context) error {
	if c.accept != "" && !c.force {
		return invalid("--accept requires --force")
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	return c.publishCopies(ctx, active, nil, nil)
}

type push interface{ Publish(context.Context) error }

type pushReview struct {
	Displaced []string `json:"displaced,omitempty"`

	Name      string            `json:"name"`
	Base      string            `json:"base"`
	Target    string            `json:"target"`
	Changes   []string          `json:"changes,omitempty"`
	Commits   map[string]string `json:"commits,omitempty"`
	Packages  map[string]string `json:"packages,omitempty"`
	Published bool              `json:"published"`
}

// Only receipts from the installed graph can select endpoints or credentials.
// Local candidates are read as data, even if they change a server declaration.
func (c *command) publishedHeads(ctx context.Context, active workspace.Context, state *engine.State, selected []string) (map[string]string, error) {
	targets := map[string]engine.Record{}
	for _, r := range state.Records {
		if name, ok := strings.CutPrefix(r.Object, "GitRepository/"); ok && r.Action == "publish" && len(r.Receipts) > 0 {
			targets[name] = r
		}
	}
	names := slices.Sorted(maps.Keys(targets))
	revisions := make([]string, len(names))
	err := parallel.Each(ctx, len(names), func(ctx context.Context, i int) error {
		name := names[i]
		r := targets[name]
		repo, reader, err := publishedCopy(ctx, c.Store, active, name, r)
		if err != nil {
			return onlineError(err)
		}
		if c.force && slices.Contains(selected, name) {
			head, err := repo.RemoteHead(ctx, reader)
			if err != nil {
				return onlineError(err)
			}
			revisions[i] = head
			return nil
		}
		status, err := repo.SyncBranch(ctx, reader, r.Receipts[0].Basis, true)
		if err != nil {
			return onlineError(err)
		}
		if status.State != "in-sync" && status.State != "ahead" {
			return workspace.Diverged
		}
		revisions[i] = status.Server
		return nil
	})
	if err != nil {
		return nil, err
	}
	heads := map[string]string{}
	for i, name := range names {
		heads[name] = revisions[i]
	}
	return heads, nil
}

func (c *command) publishCopies(ctx context.Context, active workspace.Context, proposal *workspace.BlueprintProposal, changes []string) error {
	lock := active.PublishLock
	if proposal != nil {
		lock = active.OnlineEdit
	}
	release, err := lock()
	if err != nil {
		return err
	}
	defer release()
	if point, err := active.Recovery(); err != nil {
		return err
	} else if point != nil {
		return errors.New("state.recovery-required")
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	if state.OpenIntents().HasReplacement() {
		return pendingReplacement
	}
	if proposal == nil && state.Last != nil && !state.Last.Complete {
		return errors.New("apply.pending-object")
	}
	view := active
	if proposal != nil {
		head, err := active.Head(ctx)
		if err != nil || head != proposal.Original {
			return workspace.Diverged
		}
		view = proposal.View
	}
	local, b, err := localHeads(ctx, c.Store, view)
	if err != nil {
		return err
	}
	names := slices.Sorted(maps.Keys(local))
	if proposal != nil {
		names = []string{api.Blueprint}
	} else if c.selector != "" {
		names, err = labelNames(b.Objects, api.GitRepository, c.selector, false)
		if err != nil {
			return err
		}
	} else if c.name != "" {
		names = strings.Split(c.name, ",")
	}
	if len(names) == 0 {
		return serverRequired
	}
	seen := map[string]bool{}
	for _, name := range names {
		if _, ok := local[name]; !ok || seen[name] {
			return invalid("unknown or repeated repository")
		}
		seen[name] = true
		if err := providers.CheckProtection(c.Store, active.ID, name); err != nil {
			return err
		}
		if local[name] == "" || len(state.Records["GitRepository/"+name].Receipts) == 0 {
			return serverRequired
		}
	}
	heads, err := c.publishedHeads(ctx, view, state, names)
	if err != nil {
		return err
	}
	if proposal != nil && heads[api.Blueprint] != proposal.Base {
		return workspace.Diverged
	}
	initial := maps.Clone(heads)
	reviews := make([]pushReview, 0, len(names))
	var pushes []push
	var effects []map[string]any
	for _, name := range names {
		base, target := heads[name], local[name]
		if base == "" {
			return serverRequired
		}
		row := pushReview{Name: name, Base: base, Target: target, Changes: changes, Published: target == base}
		if target != base {
			heads[name] = target
			var result copyCheck
			err = checkCopies(ctx, c.Store, view, heads, name, "", &result)
			// Offline checks can establish whole and contract. The independent
			// reviewer is required to establish the plan against live sources.
			if err != nil {
				if len(result.Checks.Failures) == 0 {
					return err
				}
				for _, f := range result.Checks.Failures {
					if f.Level != "plan" {
						return err
					}
				}
			}
			for dep, rev := range result.Commits {
				if dep == api.Blueprint && heads[dep] == "" {
					continue
				}
				if rev != "" && heads[dep] != rev {
					return errors.New("compatibility.not-compatible: unpublished dependency")
				}
			}
			if !slices.ContainsFunc(result.plan.Steps, func(s plan.Step) bool { return s.Object == "GitRepository/"+name && s.Action == "publish" }) {
				return serverRequired
			}
			row.Commits = result.Commits
			row.Packages = providers.ReviewPackages(result.plan)
			record := state.Records["GitRepository/"+name]
			if c.force {
				repo, reader, err := publishedCopy(ctx, c.Store, view, name, record)
				if err != nil {
					return onlineError(err)
				}
				comparison, err := repo.InspectImport(ctx, reader, record.Receipts[0].Basis)
				if err != nil {
					return onlineError(err)
				}
				comparison.Close()
				if comparison.Original != target || comparison.Target != base {
					return workspace.Diverged
				}
				row.Displaced = comparison.Displaced
				effect := map[string]any{"class": "data-loss", "object": record.Object, "head": target, "server": base, "project": record.Receipts[0].UID, "route": record.Receipts[0].Name, "lost": row.Displaced, "commits": row.Commits, "packages": row.Packages}
				if len(row.Displaced) > 0 {
					replacement, err := providers.PlanReplacement(ctx, c.Store, view, record, result.plan, result.Commits, base, result.Checks)
					if err != nil && !c.dry {
						return onlineError(err)
					}
					if err == nil {
						effect["review"] = replacement.Pin()
						pushes = append(pushes, replacement)
					} else {
						effect["approvalRequired"] = true
					}
				}
				effects = append(effects, effect)
			}
			if !c.dry && len(row.Displaced) == 0 {
				push, err := providers.PlanPush(ctx, c.Store, view, record, result.plan, result.Commits, base, result.Checks)
				if err != nil {
					return onlineError(err)
				}
				pushes = append(pushes, push)
			}
		}
		reviews = append(reviews, row)
	}
	preview := map[string]any{"repositories": reviews}
	c.result = preview
	pins := map[string]string{}
	for _, row := range reviews {
		maps.Copy(pins, row.Commits)
		pins[row.Name] = row.Target
	}
	changing := slices.ContainsFunc(reviews, func(r pushReview) bool { return !r.Published }) || proposal != nil && proposal.Original != proposal.Target
	if len(effects) > 0 || changing {
		if err = c.sensitive(active.ID, strings.Join(names, ","), nil, pins, effects, preview); err != nil || c.dry {
			return err
		}
	} else if c.dry {
		return nil
	} else if c.accept != "" {
		return errors.New("safety.acceptance-required")
	}
	for i, n := 0, 0; i < len(reviews); i++ {
		row := &reviews[i]
		if row.Published {
			continue
		}
		now, err := c.publishedHeads(ctx, view, state, names)
		if err != nil {
			return err
		}
		if !maps.Equal(now, initial) {
			return workspace.Diverged
		}
		if err = c.pushed(ctx, pushes[n]); err != nil {
			return err
		}
		n++
		row.Published = true
		initial[row.Name] = row.Target
		if proposal == nil {
			record := state.Records["GitRepository/"+row.Name]
			repo, reader, err := publishedCopy(ctx, c.Store, active, row.Name, record)
			if err != nil {
				return err
			}
			status, err := repo.SyncBranch(ctx, reader, row.Target, false)
			if err != nil {
				return onlineError(err)
			}
			if status.Server != row.Target {
				return workspace.Diverged
			}
		}
	}
	if proposal != nil {
		reader, err := providers.PublishedReader(ctx, c.Store, active, state.Records["GitRepository/"+api.Blueprint])
		if err != nil {
			return onlineError(err)
		}
		return onlineError(active.AcceptBlueprint(ctx, proposal, reader))
	}
	return nil
}

func (c *command) pushed(ctx context.Context, p push) error {
	if err := p.Publish(ctx); err != nil {
		return onlineError(err)
	}
	c.finished = true
	return nil
}

func localHeads(ctx context.Context, store workspace.Store, active workspace.Context) (map[string]string, *blueprint.Admission, error) {
	head, files, err := active.Read(ctx)
	if err != nil {
		return nil, nil, err
	}
	pkgs, err := store.PackagesContext(ctx)
	if err != nil {
		return nil, nil, err
	}
	b, err := blueprint.Resolve(ctx, files, pkgs)
	if err != nil {
		return nil, nil, err
	}
	heads, err := active.LayerHeads(ctx, b.Objects, nil, head)
	return heads, b, err
}
