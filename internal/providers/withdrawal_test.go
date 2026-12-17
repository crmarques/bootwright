package providers

import (
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func TestWithdrawnRoot(t *testing.T) {
	child := object{"metadata": object{"name": "sample", "namespace": "apps"}}
	automated := object{"prune": false}
	entry := object{"kind": "Application", "name": "sample", "namespace": "apps", "status": "OutOfSync", "requiresPruning": true}
	root := object{"spec": object{"syncPolicy": object{"automated": automated}}, "status": object{"operationState": object{"phase": "Succeeded"}, "resources": []any{entry}, "sync": object{"status": "OutOfSync", "revision": "after"}}}
	if !rootWithdrawn(root, child, "after") || rootWithdrawn(root, child, "before") {
		t.Fatal("revision")
	}
	automated["prune"] = true
	if rootWithdrawn(root, child, "after") {
		t.Fatal("cascading root")
	}
	automated["prune"] = false
	entry["requiresPruning"] = false
	if rootWithdrawn(root, child, "after") {
		t.Fatal("entry is desired")
	}
	entry["requiresPruning"] = true
	root["operation"] = object{}
	if rootWithdrawn(root, child, "after") {
		t.Fatal("active operation")
	}
}

func TestWithdrawalInventory(t *testing.T) {
	const key = "v1/ConfigMap/demo/config"
	tags := object{"argocd.argoproj.io/tracking-id": "app:/ConfigMap:demo/config"}
	live := object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": object{"uid": "one", "resourceVersion": "1", "namespace": "demo", "name": "config", "annotations": tags}}
	app := object{"metadata": object{"name": "app"}, "status": object{"resources": []any{object{"name": "config", "kind": "ConfigMap", "status": "Synced", "namespace": "demo"}}}}
	f := &retirementCluster{testCluster: testCluster{objects: map[string]object{key: live}}}
	v := withdrawalView{cluster: cluster{f, "cluster"}, app: app, proof: retirementReview{Resources: map[string]reviewedResource{key: {"one", "1"}}}}
	s := plan.Step{Action: "remove"}
	r := engine.Record{Receipts: []engine.Receipt{{Kind: "Kubernetes", Name: key, UID: "one", Basis: "cluster"}}}
	ctx := t.Context()
	if err := v.inventory(ctx, s, r, false); err != nil {
		t.Fatal(err)
	}
	tags["argocd.argoproj.io/sync-options"] = "Delete=false"
	if v.inventory(ctx, s, r, false) == nil {
		t.Fatal("protected object")
	}
	s.Action = "detach"
	if err := v.inventory(ctx, s, r, false); err != nil {
		t.Fatal(err)
	}
	metadata(live)["uid"] = "two"
	if v.inventory(ctx, s, r, false) == nil {
		t.Fatal("replacement")
	}
	v.app = nil
	delete(f.objects, key)
	if v.inventory(ctx, s, r, false) == nil {
		t.Fatal("lost retained resource")
	}
	s.Action = "remove"
	if err := v.inventory(ctx, s, r, false); err != nil {
		t.Fatal(err)
	}
}

// Proves: PACKAGES-56, DESTROY-24
func TestRevertedPoliciesStayForTheUndo(t *testing.T) {
	const key = "nmstate.io/v1/NodeNetworkConfigurationPolicy//storage"
	live := object{"apiVersion": "nmstate.io/v1", "kind": "NodeNetworkConfigurationPolicy", "metadata": object{"uid": "one", "resourceVersion": "1", "name": "storage", "annotations": object{"argocd.argoproj.io/tracking-id": "app:nmstate.io/NodeNetworkConfigurationPolicy:/storage"}}}
	app := object{"metadata": object{"name": "app"}, "status": object{"resources": []any{object{"group": "nmstate.io", "name": "storage", "kind": "NodeNetworkConfigurationPolicy", "status": "Synced"}}}}
	f := &retirementCluster{testCluster: testCluster{objects: map[string]object{key: live}}}
	v := withdrawalView{cluster: cluster{f, "cluster"}, app: app, proof: retirementReview{Resources: map[string]reviewedResource{key: {"one", "1"}}}}
	s := plan.Step{Action: "remove"}
	r := engine.Record{Receipts: []engine.Receipt{{Kind: "Kubernetes", Name: key, UID: "one", Basis: "cluster"}}}
	ctx := t.Context()
	if v.inventory(ctx, s, r, false) == nil {
		t.Fatal("cascaded a node network policy without an undo")
	}
	if err := v.inventory(ctx, s, r, true); err != nil {
		t.Fatal(err)
	}
	v.app = nil
	if err := v.inventory(ctx, s, r, true); err != nil {
		t.Fatal("the orphaned policy must stay for the undo", err)
	}
	metadata(live)["uid"] = "two"
	if v.inventory(ctx, s, r, true) == nil {
		t.Fatal("accepted a replaced policy")
	}
	delete(f.objects, key)
	if err := v.inventory(ctx, s, r, true); err != nil {
		t.Fatal(err)
	}
}

func TestDetachCannotRevokeAccess(t *testing.T) {
	now := time.Now()
	s := plan.Step{ID: "step", Action: "detach", Request: "original"}
	r := engine.Record{Outcome: "done", Creator: "apply", Request: s.Request}
	p := retirementReview{Context: "owner", ClusterID: "cluster", Step: s.ID, Request: s.Request, Disposition: s.Action, Checked: now, Expires: now.Add(time.Minute), Receiver: "new", AccessVerified: true}
	if !p.validFor(now, "owner", "cluster", s, r) {
		t.Fatal("valid transfer")
	}
	p.RevokeAccess = true
	if p.validFor(now, "owner", "cluster", s, r) {
		t.Fatal("detachment would revoke access")
	}
}
