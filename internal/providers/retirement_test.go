package providers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type retirementCluster struct {
	testCluster
	deletes int
}

func (c *retirementCluster) Command(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	if args[0] != "delete" {
		return c.testCluster.Command(ctx, in, args...)
	}
	var body object
	if len(args) != 5 || args[1] != "--raw" || args[2] != "/api/v1/namespaces/demo/configmaps/config" || args[3] != "-f" || args[4] != "-" || json.Unmarshal(in, &body) != nil || textField(body, "preconditions.uid") != "original" || textField(body, "preconditions.resourceVersion") != "7" || body["propagationPolicy"] != "Orphan" {
		return nil, errors.New("unsafe deletion")
	}
	c.deletes++
	delete(c.objects, "v1/ConfigMap/demo/config")
	return nil, errors.New("reply lost")
}

func TestDirectRetirement(t *testing.T) {
	ctx := t.Context()
	key := "v1/ConfigMap/demo/config"
	meta := object{"namespace": "demo", "name": "config", "uid": "original", "resourceVersion": "7"}
	f := &retirementCluster{testCluster: testCluster{objects: map[string]object{key: {"apiVersion": "v1", "kind": "ConfigMap", "metadata": meta}}}}
	s := plan.Step{ID: "run", Action: "remove", Request: "request"}
	rec := engine.Record{Identity: "identity", Outcome: "done", Creator: "owner", Request: "request", Receipts: []engine.Receipt{{Kind: "Kubernetes", UID: "original", Name: key, Basis: "cluster"}}}
	review := retirementReview{Context: "context", Step: s.ID, ClusterID: "cluster", Request: s.Request, Disposition: "remove", Checked: time.Now(), Expires: time.Now().Add(time.Minute), Exclusive: true, ConsumersStopped: true, Resources: map[string]reviewedResource{key: {"original", "7"}}}
	d := directRetirement{owner: "context", review: func() (retirementReview, error) { return review, nil }, access: func(context.Context) (cluster, error) { return cluster{f, "cluster"}, nil }}
	for k, v := range (object{"uid": "other", "resourceVersion": "8", "finalizers": []any{"cascade"}, "annotations": object{"argocd.argoproj.io/sync-options": "Delete=false"}}) {
		old := meta[k]
		meta[k] = v
		if _, err := d.Observe(ctx, s, rec); err == nil {
			t.Fatalf("accepted %s", k)
		}
		if old == nil {
			delete(meta, k)
		} else {
			meta[k] = old
		}
	}
	review.ConsumersStopped = false
	if _, err := d.Observe(ctx, s, rec); err == nil {
		t.Fatal("live consumer")
	}
	review.ConsumersStopped = true
	review.Disposition = "detach"
	s.Action = "detach"
	if _, err := d.Observe(ctx, s, rec); err == nil {
		t.Fatal("no receiver")
	}
	review.Receiver = "operator"
	review.AccessVerified = true
	if o, err := d.Observe(ctx, s, rec); err != nil || !o.Verified || o.Identity != rec.Identity {
		t.Fatal(err, o)
	}
	s.Action = "remove"
	review.Disposition = "remove"
	o, err := d.Observe(ctx, s, rec)
	if err != nil || !o.Verified {
		t.Fatal(err, o)
	}
	rec.Outcome = "retiring"
	rec.Disposition = s.Action
	if err = d.Remove(ctx, s, rec); err == nil || f.deletes != 1 {
		t.Fatal(err, f.deletes)
	}
	if o, err = d.Observe(ctx, s, rec); err != nil || o.State != "absent" || !o.Stopped {
		t.Fatal(err, o)
	}
	if err = d.Remove(ctx, s, rec); err != nil || f.deletes != 1 {
		t.Fatal(err)
	}
}

// Proves: PACKAGES-56
func TestDirectRetirementLeavesRevertedResources(t *testing.T) {
	ctx := t.Context()
	key := "nmstate.io/v1/NodeNetworkConfigurationPolicy//storage"
	f := &retirementCluster{testCluster: testCluster{objects: map[string]object{key: {"apiVersion": "nmstate.io/v1", "kind": "NodeNetworkConfigurationPolicy", "metadata": object{"name": "storage", "uid": "original", "resourceVersion": "7"}}}}}
	s := plan.Step{ID: "run", Action: "remove", Request: "request"}
	rec := engine.Record{Identity: "identity", Outcome: "done", Creator: "owner", Request: "request", Receipts: []engine.Receipt{{Kind: "Kubernetes", UID: "original", Name: key, Basis: "cluster"}}}
	review := retirementReview{Context: "context", Step: s.ID, ClusterID: "cluster", Request: s.Request, Disposition: "remove", Checked: time.Now(), Expires: time.Now().Add(time.Minute), Exclusive: true, ConsumersStopped: true, Resources: map[string]reviewedResource{key: {"original", "7"}}}
	d := directRetirement{owner: "context", review: func() (retirementReview, error) { return review, nil }, access: func(context.Context) (cluster, error) { return cluster{f, "cluster"}, nil }}
	if _, err := d.Observe(ctx, s, rec); err == nil {
		t.Fatal("a policy without a reverting step is not a direct deletion")
	}
	d.reverted = true
	if o, err := d.Observe(ctx, s, rec); err != nil || o.State != "absent" || !o.Stopped || f.deletes != 0 || f.objects[key] == nil {
		t.Fatal("the reverted policy must stay for the undo", o, err)
	}
}
