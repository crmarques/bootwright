package providers

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

var transferConflict = errors.New("engine.invalid: unproved transfer")

type childStep struct {
	*packageStep
	route gitRoute
	entry delivery.Entry
}

func (p *runtime) child(s plan.Step) (childStep, error) {
	step, err := p.packageStep(s)
	if err != nil {
		return childStep{}, err
	}
	for _, id := range s.Needs {
		pair := p.steps[id]
		if pair.Action != "authorize" {
			continue
		}
		spec := p.index[pair.Object].Spec.(*api.GitOpsBindingSpec)
		if spec.RepositoryRef != s.Binding.RepositoryRef || pair.Target != step.clusterName() {
			continue
		}
		d, err := p.route(pair, spec)
		if err != nil {
			return childStep{}, err
		}
		entry, ok := p.entries[s.Binding.ID()+"/"+s.FlowStep]
		if !ok || entry.Repository != d.name || s.Application == nil || entry.Path != s.Application.Path {
			return childStep{}, transferConflict
		}
		return childStep{step, d, entry}, nil
	}
	return childStep{}, transferConflict
}

func (d childStep) ExclusiveResource() string { return d.route.ExclusiveResource() }

func (d childStep) desired(ctx context.Context, s plan.Step, revision string) (object, error) {
	if !s.Application.Existing || !s.Candidate.Existing {
		return nil, transferConflict
	}
	tree, err := d.tree(ctx, d.entry.Repository)
	if err != nil {
		return nil, err
	}
	return d.desiredFrom(tree, revision)
}

func (d childStep) desiredFrom(tree map[string][]byte, revision string) (object, error) {
	raw := tree[d.entry.Path]
	if err := d.entry.Check(raw); err != nil {
		return nil, err
	}
	var app object
	if yaml.Unmarshal(raw, &app) != nil {
		return nil, transferConflict
	}
	if revision != "" {
		pathValue(app, "spec.source").(object)["targetRevision"] = revision
	}
	return app, nil
}

func synced(app object, commit, renderer string) bool {
	if commit == "" || textField(app, "status.sync.status") != "Synced" || textField(app, "status.sync.revision") != commit || textField(app, "status.health.status") != "Healthy" || textField(app, "status.operationState.phase") != "Succeeded" || textField(app, "status.operationState.syncResult.revision") != commit || !strings.EqualFold(textField(app, "status.sourceType"), renderer) {
		return false
	}
	for _, c := range []string{"ComparisonError", "InvalidSpecError", "SyncError", "SharedResourceWarning"} {
		conditions, _ := pathValue(app, "status.conditions").([]any)
		for _, value := range conditions {
			v, _ := value.(object)
			if textField(v, "type") == c {
				return false
			}
		}
	}
	return true
}
func trackingID(name string, r api.ResourceCheck) string {
	group, _, has := strings.Cut(r.APIVersion, "/")
	if !has {
		group = ""
	}
	return name + ":" + group + "/" + r.Kind + ":" + r.Namespace + "/" + r.Name
}

func tracks(app, child object) bool {
	name := resource(app).Name
	r := resource(child)
	annotations, _ := metadata(child)["annotations"].(object)
	labels, _ := metadata(child)["labels"].(object)
	if owner, ok := annotations["argocd.argoproj.io/tracking-id"]; ok {
		if owner != trackingID(name, r) {
			return false
		}
	} else if labels["app.kubernetes.io/instance"] != name {
		return false
	}
	group, _, has := strings.Cut(r.APIVersion, "/")
	if !has {
		group = ""
	}
	list, _ := pathValue(app, "status.resources").([]any)
	for _, value := range list {
		item, _ := value.(object)
		if textField(item, "group") == group && textField(item, "kind") == r.Kind && textField(item, "namespace") == r.Namespace && textField(item, "name") == r.Name && textField(item, "status") == "Synced" {
			return true
		}
	}
	return false
}

func (d childStep) verifyEffects(ctx context.Context, s plan.Step, r engine.Record, a routeAccess, app object, before bool, checkParity bool) ([]engine.Receipt, error) {
	set, err := d.resources(ctx, s, r)
	if err != nil {
		return nil, err
	}
	if checkParity {
		if err = d.parity(ctx, a, s, set.render); err != nil {
			return nil, err
		}
	}
	var direct engine.Record
	if checkParity && s.Action == "adopt" {
		state, err := d.active.Records()
		if err != nil {
			return nil, err
		}
		direct = state.Records[strings.TrimSuffix(s.ID, "/adopt")]
		if direct.Outcome != "done" {
			return nil, engine.AwaitingInput
		}
	}
	var receipts []engine.Receipt
	for _, want := range set.objects {
		ref := resource(want)
		got, err := set.c.get(ctx, ref)
		if err != nil {
			return nil, err
		}
		if ref.Kind == "ClusterVersion" {
			state, e := d.active.Records()
			if e != nil {
				return nil, e
			}
			if api.RoleOf(d.run.Binding.Addon.Name) != api.RoleClusterRelease || !releaseHandoff(state.Records["OpenShiftCluster/"+d.clusterName()], set.c.id, got, want, before) {
				return nil, transferConflict
			}
			if before {
				continue
			}
		}
		if before && s.Action != "adopt" {
			if got != nil {
				return nil, diagnostics.ErrForeign
			}
			continue
		}
		if got == nil || !sameContent(got, want) {
			return nil, transferConflict
		}
		receipt := engine.Receipt{Kind: "Kubernetes", Name: keyOf(ref), UID: uid(got), Basis: set.c.id}
		if checkParity && s.Action == "adopt" && !slices.Contains(direct.Receipts, receipt) {
			return nil, transferConflict
		}
		if !before && !tracks(app, got) {
			return nil, transferConflict
		}
		if before {
			annotations, _ := metadata(got)["annotations"].(object)
			if annotations["argocd.argoproj.io/tracking-id"] != nil {
				return nil, transferConflict
			}
		}
		receipts = append(receipts, receipt)
	}
	if !checkParity {
		if !reviewedInventory(s.ID, r.Receipts, receipts, a.proof) {
			return nil, transferConflict
		}
		for i := range set.approvals {
			set.approvals[i].delegated = true
		}
	}
	if !before {
		ok, err := set.c.ready(ctx, set.step.Ready, set.values)
		if err != nil || !ok {
			return nil, transferConflict
		}
		if ok, err = set.c.installed(ctx, set.approvals); err != nil || !ok {
			return nil, transferConflict
		}
		for _, f := range set.step.Failed {
			yes, err := set.c.check(ctx, f.Check, set.values, true)
			if err != nil || yes {
				return nil, transferConflict
			}
		}
	}
	return receipts, nil
}

func (d childStep) canStage(ctx context.Context, a routeAccess) error {
	want := d.route.root(a)
	root, err := a.get(ctx, resource(want))
	if err != nil {
		return err
	}
	state, err := d.active.Records()
	if err != nil {
		return err
	}
	prior := state.Records[d.route.id+"/activate"]
	if root == nil {
		if prior.Outcome != "" {
			return transferConflict
		}
		return nil
	}
	if prior.Outcome != "done" || prior.Identity != a.id+"/"+uid(root) || a.watched == "" || a.watched == a.target || !sameContent(root, want) || digest(root["spec"]) != digest(want["spec"]) || !synced(root, a.watched, "Directory") {
		return transferConflict
	}
	if !slices.Contains(prior.Receipts, engine.Receipt{Kind: "Root", Name: d.route.name, UID: uid(root), Basis: a.watched}) {
		return transferConflict
	}
	files, err := a.copy.Files(ctx, a.watched)
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.Path() == d.entry.Path {
			return transferConflict
		}
	}
	return nil
}

func (d childStep) observe(ctx context.Context, s plan.Step, r engine.Record, a routeAccess, active bool) (engine.Observation, error) {
	var o engine.Observation
	desired, err := d.desired(ctx, s, "")
	if err != nil {
		return o, err
	}
	ref := resource(desired)
	o.Pin = digest([]string{a.id, a.target, d.entry.Path, s.Request})
	got, err := a.get(ctx, ref)
	engine.ReportCheck(ctx, engine.Child, err == nil && got != nil)
	if err != nil {
		return o, err
	}
	if got == nil {
		if active || r.Outcome != "" {
			return o, transferConflict
		}
		if err = d.canStage(ctx, a); err != nil {
			return o, err
		}
		if _, err = d.verifyEffects(ctx, s, r, a, nil, true, true); err != nil {
			return o, err
		}
		o.State, o.Stopped = "absent", true
		return o, nil
	}
	revision := a.target
	if textField(got, "spec.source.targetRevision") == a.target && !active {
		pathValue(desired, "spec.source").(object)["targetRevision"] = a.target
	} else {
		root, err := a.get(ctx, resource(d.route.root(a)))
		revision = a.watched
		if err != nil || !sameContent(root, d.route.root(a)) || digest(root["spec"]) != digest(d.route.root(a)["spec"]) || !tracks(root, got) || !synced(root, revision, "Directory") {
			return o, transferConflict
		}
	}
	if !sameContent(got, desired) || digest(got["spec"]) != digest(desired["spec"]) || !synced(got, revision, s.Candidate.Renderer) {
		return o, transferConflict
	}
	receipt := engine.Receipt{Kind: "Application", Name: keyOf(ref), UID: uid(got), Basis: a.id}
	if !slices.Contains(r.Receipts, receipt) {
		saved, err := d.active.Outputs(s.ID+"/stage", attempt(r))
		if err != nil || string(saved["uid"]) != receipt.UID || string(saved["cluster"]) != a.id {
			return o, transferConflict
		}
	}
	effects, err := d.verifyEffects(ctx, s, r, a, got, false, !active)
	if err != nil {
		return o, err
	}
	o.State, o.Identity, o.Verified, o.Refresh = "present", a.id+"/"+uid(got), true, true
	o.Receipts = append(effects, receipt, engine.Receipt{Kind: "Revision", Name: d.entry.Path, UID: revision, Basis: s.Candidate.Digest})
	o.Advanced = len(r.Receipts) > 0 && !slices.Equal(o.Receipts, r.Receipts)
	return o, nil
}

func (d gitRoute) authorized(ctx context.Context) (routeAccess, error) {
	state, err := d.active.Records()
	if err != nil {
		return routeAccess{}, err
	}
	rec := state.Records[d.id]
	if rec.Outcome != "done" || rec.Request != d.steps[d.id].Request {
		return routeAccess{}, engine.AwaitingInput
	}
	wiring, err := d.wiring(ctx, rec, false)
	if err != nil || !wiring.Verified {
		return routeAccess{}, transferConflict
	}
	return d.open(ctx)
}

func (d childStep) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	a, err := d.route.authorized(ctx)
	if err != nil {
		return engine.Observation{}, err
	}
	state, err := d.active.Records()
	if err != nil {
		return engine.Observation{}, err
	}
	return d.observe(ctx, s, r, a, d.transferred(state, r))
}

// A promotion can mix new children with children already under a live root.
// Only the new ones can enter initial handover again.
func (d childStep) transferred(state *engine.State, r engine.Record) bool {
	root := state.Records[d.route.id+"/activate"]
	return r.Outcome == "done" && r.Identity != "" && slices.ContainsFunc(root.Receipts, func(receipt engine.Receipt) bool {
		return receipt.Kind == "Child" && receipt.Name == d.entry.Path && receipt.UID == r.Identity
	})
}

func waitApplication(ctx context.Context, c cluster, want object, revision, renderer string) (object, error) {
	for {
		got, err := c.get(ctx, resource(want))
		engine.ReportCheck(ctx, engine.Application, err == nil && got != nil)
		if err != nil {
			return nil, err
		}
		if got == nil || digest(got["spec"]) != digest(want["spec"]) {
			return nil, transferConflict
		}
		if synced(got, revision, renderer) {
			return got, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func (d childStep) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	a, err := d.route.authorized(ctx)
	if err != nil {
		return err
	}
	if r.ApprovedPin != digest([]string{a.id, a.target, d.entry.Path, s.Request}) {
		return transferConflict
	}
	want, err := d.desired(ctx, s, a.target)
	if err != nil {
		return err
	}
	if err = d.canStage(ctx, a); err != nil {
		return err
	}
	if _, err = d.verifyEffects(ctx, s, r, a, nil, true, true); err != nil {
		return err
	}
	body, err := json.Marshal(want)
	if err != nil {
		return err
	}
	raw, err := a.Command(ctx, body, "create", "-f", "-", "-o", "json")
	if err != nil {
		return err
	}
	var created object
	if json.Unmarshal(raw, &created) != nil || uid(created) == "" || !sameContent(created, want) {
		return transferConflict
	}
	if err = d.active.SaveOutputs(s.ID+"/stage", attempt(r), map[string][]byte{"uid": []byte(uid(created)), "cluster": []byte(a.id)}); err != nil {
		return err
	}
	set, err := d.resources(ctx, s, r)
	if err != nil {
		return err
	}
	if err = a.wait(ctx, set); err != nil {
		return err
	}
	_, err = waitApplication(ctx, a.cluster, want, a.target, s.Candidate.Renderer)
	return err
}

type activation struct{ gitRoute }

func (d gitRoute) root(a routeAccess) object {
	name := "root-" + d.name
	app := marked("Application", name, d.namespace, a.mark)
	app["spec"] = object{"project": name, "source": object{"repoURL": a.access.reader.URL, "targetRevision": d.repo.Branch, "path": path.Join("argocd/clusters", d.target)}, "destination": object{"server": localAPI, "namespace": d.namespace}, "syncPolicy": object{"automated": object{"selfHeal": true, "prune": false}}}
	return app
}

func sameTransfer(now, prior []engine.Receipt, active bool, a routeAccess) bool {
	if slices.Equal(now, prior) {
		return true
	}
	// An existing child advances from the leased base to the promoted
	// commit. Neither the effect identities nor the pinned render may change.
	if !active || len(now) < 2 || len(now) != len(prior) || a.proof.Base == nil {
		return false
	}
	n := len(now) - 1
	before, after := prior[n], now[n]
	if before.Kind != "Revision" || before.UID != *a.proof.Base || after.UID != a.target {
		return false
	}
	before.UID = after.UID
	return before == after && slices.Equal(now[:n], prior[:n])
}

func (d activation) children(ctx context.Context, s plan.Step, a routeAccess, active bool) ([]engine.Receipt, error) {
	state, err := d.active.Records()
	if err != nil {
		return nil, err
	}
	tree, err := d.tree(ctx, d.name)
	if err != nil {
		return nil, err
	}
	expected := map[string]bool{}
	var receipts []engine.Receipt
	for _, id := range s.Needs {
		if id == "GitRepository/"+d.name {
			continue
		}
		st := d.steps[id]
		rec := state.Records[id]
		if rec.Outcome != "done" || rec.Request != st.Request {
			return nil, engine.AwaitingInput
		}
		child, err := d.child(st)
		if err != nil || child.route.id != d.id {
			return nil, transferConflict
		}
		owned := active || child.transferred(state, rec)
		o, err := child.observe(ctx, st, rec, a, owned)
		if err != nil {
			return nil, err
		}
		if !o.Verified || o.Identity != rec.Identity || !sameTransfer(o.Receipts, rec.Receipts, owned, a) {
			return nil, transferConflict
		}
		expected[child.entry.Path] = true
		receipts = append(receipts, engine.Receipt{Kind: "Child", Name: child.entry.Path, UID: o.Identity, Basis: a.target})
	}
	for file := range tree {
		if strings.HasPrefix(file, path.Join("argocd/clusters", d.target)+"/") && !expected[file] {
			return nil, transferConflict
		}
	}
	return receipts, nil
}
func (d activation) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var o engine.Observation
	a, err := d.authorized(ctx)
	if err != nil {
		return o, err
	}
	if a.watched != a.target {
		return o, engine.AwaitingInput
	}
	o.Pin = digest([]string{a.id, a.target, a.mark})
	want := d.root(a)
	root, err := a.get(ctx, resource(want))
	if err != nil {
		return o, err
	}
	if root != nil && r.Identity != "" && r.Request != s.Request {
		if r.Identity != a.id+"/"+uid(root) {
			return o, transferConflict
		}
		if err = d.waitHandoff(ctx, s, a); err != nil {
			return o, err
		}
		root, err = a.get(ctx, resource(want))
		if err != nil || root == nil {
			return o, transferConflict
		}
	}
	children, err := d.children(ctx, s, a, root != nil)
	if err != nil {
		return o, err
	}
	if root == nil {
		if r.Outcome != "" {
			return o, transferConflict
		}
		o.State, o.Stopped = "absent", true
		return o, nil
	}
	if len(r.Receipts) == 0 && !a.owns(resource(want), uid(root), r) || len(r.Receipts) != 0 && !slices.ContainsFunc(r.Receipts, func(v engine.Receipt) bool { return v.Kind == "Root" && v.Name == d.name && v.UID == uid(root) }) {
		return o, transferConflict
	}
	if !sameContent(root, want) || digest(root["spec"]) != digest(want["spec"]) || !synced(root, a.target, "Directory") {
		return o, transferConflict
	}
	o.State, o.Identity, o.Verified, o.Refresh = "present", a.id+"/"+uid(root), true, true
	o.Receipts = append(children, engine.Receipt{Kind: "Root", Name: d.name, UID: uid(root), Basis: a.target})
	o.Advanced = len(r.Receipts) > 0 && !slices.Equal(o.Receipts, r.Receipts)
	return o, nil
}
func (d activation) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	a, err := d.authorized(ctx)
	if err != nil {
		return err
	}
	if a.watched != a.target || r.ApprovedPin != digest([]string{a.id, a.target, a.mark}) {
		return transferConflict
	}
	if _, err = d.children(ctx, s, a, false); err != nil {
		return err
	}
	want := d.root(a)
	if _, err = a.ensure(ctx, want, true, r); err != nil {
		return err
	}
	if err = d.waitHandoff(ctx, s, a); err != nil {
		return err
	}
	_, err = d.children(ctx, s, a, true)
	return err
}

// The root and its children may finish different reconciliation cycles.
// Wait for the pinned-to-branch transition, never repair it by direct apply.
func (d activation) waitHandoff(ctx context.Context, s plan.Step, a routeAccess) error {
	root, err := waitApplication(ctx, a.cluster, d.root(a), a.target, "Directory")
	if err != nil {
		return err
	}
	state, err := d.active.Records()
	if err != nil {
		return err
	}
	for _, id := range s.Needs {
		if id == "GitRepository/"+d.name {
			continue
		}
		st := d.steps[id]
		child, err := d.child(st)
		if err != nil {
			return err
		}
		want, err := child.desired(ctx, st, "")
		if err != nil {
			return err
		}
		pinned, err := child.desired(ctx, st, a.target)
		if err != nil {
			return err
		}
		for {
			got, err := a.get(ctx, resource(want))
			engine.ReportCheck(ctx, engine.Child, err == nil && got != nil)
			if err != nil || got == nil || state.Records[id].Identity != a.id+"/"+uid(got) {
				return transferConflict
			}
			spec := digest(got["spec"])
			if spec != digest(want["spec"]) && spec != digest(pinned["spec"]) {
				return transferConflict
			}
			if spec == digest(want["spec"]) && tracks(root, got) && synced(got, a.target, st.Candidate.Renderer) {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(3 * time.Second):
			}
		}
	}
	return nil
}
