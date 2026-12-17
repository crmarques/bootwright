package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

var (
	_ engine.Withdrawer = withdrawal{}
	_ engine.Detacher   = withdrawal{}
)

type withdrawal struct {
	directRetirement
	child   childStep
	publish publication
	base    string
	paths   []string
}
type withdrawalView struct {
	cluster
	reviewedRepository
	app      object
	name     string
	promoted bool
	paused   bool
	proof    retirementReview
}

func (rt *runtime) withdrawal(guard directRetirement, r engine.Record, p retirementReview) (withdrawal, error) {
	w := withdrawal{directRetirement: guard}
	var err error
	if !p.WritersHeld || p.Withdrawal == "" || len(r.Sources) == 0 || r.Recipe.Candidate == nil || r.Recipe.Application == nil {
		return w, retirementBlocked
	}
	rt.entries, err = delivery.Applications(rt.b)
	if err != nil {
		return w, err
	}
	w.child, err = rt.child(*r.Recipe)
	if err != nil {
		return w, err
	}
	pub := w.child.route.publication
	w.base = r.Sources[pub.name]
	// The renderer retains the old tree. Only the publisher sees the deletion.
	op := *rt.op
	op.Commits = maps.Clone(r.Sources)
	op.Commits[pub.name] = p.Withdrawal
	pub.runtime = newRuntime(rt.active, rt.b, &op)
	pub.store = rt.store
	w.publish = pub
	for _, s := range op.Plan.Steps {
		if s.Action == "reconcile" && s.Binding != nil && s.Binding.ID() == r.Recipe.Binding.ID() {
			entry, ok := rt.entries[s.Binding.ID()+"/"+s.FlowStep]
			if !ok || entry.Repository != pub.name {
				return w, retirementBlocked
			}
			w.paths = append(w.paths, entry.Path)
		}
	}
	return w, nil
}

func (w withdrawal) repository(ctx context.Context, state *engine.State) (reviewedRepository, bool, error) {
	var none reviewedRepository
	id := "GitRepository/" + w.publish.name
	rec := state.Records[id]
	if rec.Outcome != "done" || len(rec.Receipts) != 1 || rec.Receipts[0].Basis != w.base {
		return none, false, retirementBlocked
	}
	repo, err := w.publish.review(ctx, rec)
	if err != nil {
		return none, false, err
	}
	if *repo.proof.Base != w.base || repo.proof.ProjectID != rec.Receipts[0].UID || repo.copy.CheckWithdrawal(ctx, w.base, repo.target, w.paths) != nil {
		return none, false, workspace.Diverged
	}
	if w.publish.spec.Managed != nil {
		remote, err := w.publish.projectAPI(ctx, repo.access, id)
		if err != nil {
			return none, false, err
		}
		project, err := remote.Inspect(ctx)
		if err != nil || project.Project <= 0 || fmt.Sprint(project.Project) != repo.proof.ProjectID || !project.Protected || project.Pending != 0 {
			return none, false, retirementBlocked
		}
	}
	read, err := repo.copy.RemoteHead(ctx, repo.access.reader)
	if err != nil {
		return none, false, err
	}
	write, err := repo.copy.RemoteHead(ctx, repo.access.writer)
	if err != nil || read != write || read != w.base && read != repo.target {
		return none, false, workspace.Diverged
	}
	return repo, read == repo.target, nil
}

func idleApplication(app object) bool {
	if app["operation"] != nil || metadata(app)["ownerReferences"] != nil || textField(app, "status.operationState.phase") != "Succeeded" {
		return false
	}
	conditions, _ := pathValue(app, "status.conditions").([]any)
	return len(conditions) == 0
}

func rootWithdrawn(root, child object, revision string) bool {
	if !idleApplication(root) || textField(root, "status.sync.revision") != revision || pathValue(root, "spec.syncPolicy.automated.prune") != false {
		return false
	}
	status := textField(root, "status.sync.status")
	if status != "Synced" && status != "OutOfSync" {
		return false
	}
	resources, _ := pathValue(root, "status.resources").([]any)
	for _, v := range resources {
		r, _ := v.(object)
		if r["kind"] == "Application" && r["name"] == resource(child).Name && r["namespace"] == resource(child).Namespace {
			return r["requiresPruning"] == true && r["status"] == "OutOfSync"
		}
	}
	return true
}

func (w withdrawal) inspect(ctx context.Context, s plan.Step, r engine.Record) (withdrawalView, error) {
	var v withdrawalView
	var err error
	v.cluster, err = w.access(ctx)
	if err != nil {
		return v, err
	}
	p, err := w.review()
	if err != nil || !p.validFor(time.Now(), w.owner, v.id, s, r) || !p.WritersHeld || r.Withdrawal != "" && r.Withdrawal != p.Withdrawal || s.Action == "remove" && !p.CascadeApproved && !w.reverted {
		return v, retirementBlocked
	}
	v.proof = p
	route := w.child.route
	state, err := route.active.Records()
	if err != nil {
		return v, err
	}
	activation := state.Records[route.id+"/activate"]
	if activation.Outcome != "done" || !slices.Contains(activation.Receipts, engine.Receipt{Kind: "Child", Name: w.child.entry.Path, UID: r.Identity, Basis: w.base}) {
		return v, retirementBlocked
	}
	v.reviewedRepository, v.promoted, err = w.repository(ctx, state)
	if err != nil {
		return v, err
	}
	expect := route.root(routeAccess{cluster: v.cluster, reviewedRepository: v.reviewedRepository, mark: digest([]string{w.owner, v.id, route.namespace, route.name})})
	root, err := v.get(ctx, resource(expect))
	if err != nil || uid(root) == "" || activation.Identity != v.id+"/"+uid(root) || !sameContent(root, expect) || digest(root["spec"]) != digest(expect["spec"]) || !idleApplication(root) {
		return v, retirementBlocked
	}
	files, err := v.copy.Files(ctx, w.base)
	if err != nil {
		return v, err
	}
	var want object
	for _, f := range files {
		if f.Path() == w.child.entry.Path {
			if w.child.entry.Check(f.Bytes()) != nil || yaml.Unmarshal(f.Bytes(), &want) != nil {
				return v, retirementBlocked
			}
		}
	}
	if want == nil || !slices.Contains(r.Receipts, engine.Receipt{Kind: "Revision", Name: w.child.entry.Path, UID: w.base, Basis: r.Recipe.Candidate.Digest}) {
		return v, retirementBlocked
	}
	if v.promoted {
		if !rootWithdrawn(root, want, v.target) {
			return v, retirementBlocked
		}
	} else if !synced(root, w.base, "Directory") {
		return v, retirementBlocked
	}
	v.name = resource(want).Name
	v.app, err = v.get(ctx, resource(want))
	if err != nil {
		return v, err
	}
	gone := v.app == nil
	if gone && (!v.promoted || r.Outcome != "retiring") {
		return v, retirementBlocked
	}
	if !gone {
		if r.Identity != v.id+"/"+uid(v.app) || !slices.Contains(r.Receipts, engine.Receipt{Kind: "Application", Name: keyOf(resource(want)), UID: uid(v.app), Basis: v.id}) || !idleApplication(v.app) || !v.promoted && !tracks(root, v.app) {
			return v, retirementBlocked
		}
		finalizers, _ := metadata(v.app)["finalizers"].([]any)
		if len(finalizers) != 0 && (s.Action != "remove" || w.reverted || len(finalizers) != 1 || finalizers[0] != "resources-finalizer.argocd.argoproj.io") {
			return v, retirementBlocked
		}
		v.paused = pathValue(v.app, "spec.syncPolicy.automated") == nil
		if v.paused {
			if !v.promoted || r.Outcome != "retiring" {
				return v, retirementBlocked
			}
			delete(pathValue(want, "spec.syncPolicy").(object), "automated")
		}
		revision := textField(v.app, "status.sync.revision")
		if revision != w.base && revision != v.target || !v.promoted && revision != w.base || !synced(v.app, revision, r.Recipe.Candidate.Renderer) || digest(want["spec"]) != digest(v.app["spec"]) {
			return v, retirementBlocked
		}
	}
	if err = v.inventory(ctx, s, r, w.reverted); err != nil {
		return v, err
	}
	return v, nil
}

// Deleting the Application must not delegate data deletion or a second
// cascade to a Kubernetes or storage controller outside this inventory.
func protectedStorageKind(kind string) bool {
	switch kind {
	case "NetworkAttachmentDefinition", "NodeNetworkConfigurationPolicy", "ClusterUserDefinedNetwork", "UserDefinedNetwork":
		return true
	case "MirrorPeer", "DRPolicy", "DRCluster", "DRPlacementControl", "DataProtectionApplication", "BackupSchedule", "Restore", "MultiClusterHub", "GitOpsCluster", "Placement":
		return true
	case "PersistentVolume", "PersistentVolumeClaim", "VolumeSnapshot", "VolumeSnapshotContent", "VolumeGroupSnapshot", "VolumeGroupSnapshotContent", "VolumeAttachment", "StorageClass", "StorageCluster", "StorageSystem", "CephCluster", "CephBlockPool", "CephFilesystem", "CephObjectStore", "ObjectBucket", "ObjectBucketClaim", "DataVolume", "VirtualMachine", "Application", "ApplicationSet":
		return true
	}
	return false
}
func (v withdrawalView) inventory(ctx context.Context, s plan.Step, r engine.Record, reverted bool) error {
	seen := map[string]bool{}
	for _, rc := range r.Receipts {
		if rc.Kind == "Application" || rc.Kind == "Revision" {
			continue
		}
		pre := v.proof.Resources[rc.Name]
		if rc.Kind != "Kubernetes" || seen[rc.Name] || pre.UID == "" || pre.UID != rc.UID || rc.Basis != v.id || pre.Version == "" {
			return retirementBlocked
		}
		seen[rc.Name] = true
		ref, err := recordedResource(rc.Name)
		if err != nil || ref.Kind == "ClusterVersion" || ref.Kind == "Namespace" || ref.Kind == "CustomResourceDefinition" || s.Action == "remove" && !reverted && protectedStorageKind(ref.Kind) {
			return retirementBlocked
		}
		got, err := v.get(ctx, ref)
		if err != nil {
			return err
		}
		if v.app == nil && s.Action == "remove" {
			// An orphaned resource stays for the run's undo, unchanged.
			if got != nil && (!reverted || uid(got) != pre.UID) {
				return retirementBlocked
			}
			continue
		}
		if uid(got) != pre.UID || textField(got, "metadata.resourceVersion") != pre.Version || v.app != nil && !tracks(v.app, got) {
			return retirementBlocked
		}
		tags, _ := metadata(got)["annotations"].(object)
		options, _ := tags["argocd.argoproj.io/sync-options"].(string)
		if s.Action == "remove" && strings.Contains(strings.ToLower(strings.Join(strings.Fields(options), "")), "delete=false") {
			return retirementBlocked
		}
	}
	resources, _ := pathValue(v.app, "status.resources").([]any)
	if len(seen) == 0 || len(v.proof.Resources) != len(seen) || v.app != nil && len(resources) != len(seen) {
		return retirementBlocked
	}
	return nil
}

func (w withdrawal) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	v, err := w.inspect(ctx, s, r)
	if err != nil {
		return engine.Observation{}, err
	}
	if v.app == nil && s.Action == "remove" {
		return engine.Observation{State: "absent", Stopped: true}, nil
	}
	return engine.Observation{State: "present", Verified: true, Identity: r.Identity, Pin: digest([]any{v.proof, v.reviewedRepository.proof})}, nil
}

func (w withdrawal) Withdrawal() string { return w.publish.op.Commits[w.publish.name] }
func (w withdrawal) Detach(ctx context.Context, s plan.Step, r engine.Record) error {
	return w.Remove(ctx, s, r)
}
func (w withdrawal) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if r.Outcome != "retiring" || s.Action != r.Disposition {
		return retirementBlocked
	}
	for range 5 {
		v, err := w.inspect(ctx, s, r)
		if err != nil {
			return err
		}
		if !v.promoted {
			if err = v.copy.Publish(ctx, v.access.writer, w.base, v.target); err != nil {
				return err
			}
			continue
		}
		if v.app == nil {
			return nil
		}
		rv := textField(v.app, "metadata.resourceVersion")
		if rv == "" {
			return retirementBlocked
		}
		ns := resource(v.app).Namespace
		patch := []object{{"op": "test", "path": "/metadata/uid", "value": uid(v.app)}, {"op": "test", "path": "/metadata/resourceVersion", "value": rv}}
		if !v.paused {
			patch = append(patch, object{"op": "remove", "path": "/spec/syncPolicy/automated"})
		} else if f, _ := metadata(v.app)["finalizers"].([]any); s.Action == "remove" && !w.reverted && len(f) == 0 {
			patch = append(patch, object{"op": "add", "path": "/metadata/finalizers", "value": []string{"resources-finalizer.argocd.argoproj.io"}})
		} else {
			pre := reviewedResource{UID: uid(v.app), Version: rv}
			data, _ := json.Marshal(object{"apiVersion": "v1", "kind": "DeleteOptions", "propagationPolicy": "Orphan", "preconditions": pre})
			path := "/apis/argoproj.io/v1alpha1/namespaces/" + ns + "/applications/" + v.name
			if _, err = v.Command(ctx, data, "delete", "--raw", path, "-f", "-"); err != nil {
				return err
			}
			continue
		}
		body, _ := json.Marshal(patch)
		if _, err = v.Command(ctx, nil, "patch", "applications.argoproj.io", v.name, "-n", ns, "--type=json", "--patch", string(body)); err != nil {
			return err
		}
	}
	return retirementBlocked
}
