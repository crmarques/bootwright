package providers

import (
	"context"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// ObserveBackup reads the published route, never an endpoint from an
// unapproved draft. A failed check leaves a usable local evidence archive.
// Do not run the apply drivers here. Even their previews may need staging.
func ObserveBackup(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State) []string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	rt := newRuntime(active, b, op)
	rt.store, rt.sealed = store, true
	entries, err := delivery.Applications(b)
	if err != nil {
		return []string{"cannot resolve GitOps applications"}
	}
	rt.entries = entries
	var gaps []string
	readers := map[string]workspace.HTTPSRemote{}
	for _, obj := range b.Objects {
		if obj.Kind != api.GitRepository {
			continue
		}
		name := obj.Metadata.Name
		remote, e := PublishedReader(ctx, store, active, state.Records[obj.Identity()])
		if e == nil {
			head, e := active.RemoteHead(ctx, remote)
			if e == nil && head != "" && head == op.Commits[name] {
				readers[name] = remote
				continue
			}
		}
		gaps = append(gaps, obj.Identity()+": published head unavailable or different from selected commit")
	}
	for _, s := range op.Plan.Steps {
		if s.Action != "activate" {
			continue
		}
		binding, ok := rt.index[s.Object].Spec.(*api.GitOpsBindingSpec)
		if !ok {
			gaps = append(gaps, s.ID+": unknown GitOps route")
			continue
		}
		route, e := rt.route(s, binding)
		if e != nil || readers[binding.RepositoryRef].URL == "" {
			gaps = append(gaps, s.ID+": no verified publication for root and children")
			continue
		}
		gaps = append(gaps, route.backupApplications(ctx, s, readers[route.name], state)...)
	}
	// Detect a branch moving while the Application statuses were collected.
	for name, remote := range readers {
		if head, e := active.RemoteHead(ctx, remote); e != nil || head != op.Commits[name] {
			gaps = append(gaps, "GitRepository/"+name+": could not confirm unchanged head after observation")
		}
	}
	if ctx.Err() != nil {
		gaps = append(gaps, "GitOps observation interrupted")
	}
	slices.Sort(gaps)
	return gaps
}

func (d gitRoute) backupApplications(ctx context.Context, s plan.Step, remote workspace.HTTPSRemote, state *engine.State) []string {
	c, err := d.access(ctx, d.target)
	if err != nil {
		return []string{s.ID + ": cluster identity unavailable"}
	}
	revision := d.op.Commits[d.name]
	a := routeAccess{cluster: c, mark: digest([]string{d.active.ID, c.id, d.namespace, d.name})}
	a.access.reader = remote
	want := d.root(a)
	root, err := c.get(ctx, resource(want))
	rec := state.Records[s.ID]
	receipt := engine.Receipt{Kind: "Root", Name: d.name, UID: uid(root), Basis: revision}
	if err != nil || !backupApplication(rec, receipt, c.id, root, want, revision, "Directory") {
		return []string{s.ID + ": root identity, health or revision unverified"}
	}
	tree, err := d.tree(ctx, d.name)
	if err != nil {
		return []string{s.ID + ": selected application sources unavailable"}
	}
	var gaps []string
	for _, id := range s.Needs {
		if id == "GitRepository/"+d.name {
			continue
		}
		if !d.backupChild(ctx, a, root, tree, revision, rec, state.Records[id], d.steps[id]) {
			gaps = append(gaps, id+": child identity, tracking, health or revision unverified")
		}
	}
	return gaps
}

func (d gitRoute) backupChild(ctx context.Context, a routeAccess, root object, tree map[string][]byte, revision string, parent, record engine.Record, st plan.Step) bool {
	child, err := d.child(st)
	if err != nil || child.route.id != d.id || st.Candidate == nil {
		return false
	}
	desired, err := child.desiredFrom(tree, "")
	if err != nil {
		return false
	}
	ref := resource(desired)
	got, err := a.get(ctx, ref)
	if err != nil || got == nil {
		return false
	}
	app := engine.Receipt{Kind: "Application", Name: keyOf(ref), UID: uid(got), Basis: a.id}
	membership := engine.Receipt{Kind: "Child", Name: child.entry.Path, UID: a.id + "/" + app.UID, Basis: revision}
	return slices.Contains(parent.Receipts, membership) && backupApplication(record, app, a.id, got, desired, revision, st.Candidate.Renderer) && tracks(root, got)
}

func backupApplication(r engine.Record, receipt engine.Receipt, clusterID string, got, want object, revision, renderer string) bool {
	return r.Outcome == "done" && receipt.UID != "" && r.Identity == clusterID+"/"+receipt.UID &&
		slices.Contains(r.Receipts, receipt) && sameContent(got, want) && digest(got["spec"]) == digest(want["spec"]) && synced(got, revision, renderer)
}
