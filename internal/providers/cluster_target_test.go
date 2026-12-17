package providers

import (
	"bytes"
	"context"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
)

// Proves: PACKAGES-51.
// The runtime has no cluster object, pin or tool, so a second derivation of
// the kubeconfig or client would fail instead of returning the resolved ones.
func TestPlayReusesResolvedTarget(t *testing.T) {
	rt := &runtime{index: map[string]api.Object{}, op: &engine.Operation{}}
	if _, err := rt.clusterTarget("east", ""); err == nil {
		t.Fatal("an unknown cluster resolved")
	}
	d := &playStep{packageStep: &packageStep{runtime: rt, step: api.Step{Ansible: &api.AnsibleStep{}}}}
	at := clusterTarget{id: "OpenShiftCluster/east", kubeconfig: []byte("resolved"), tool: "/resolved/oc"}
	var j runner.PackageJob
	if err := d.targetAccess(context.Background(), &j, cluster{}, at); err != nil {
		t.Fatal(err)
	}
	if j.OC != at.tool || !bytes.Equal(j.Kubeconfig, at.kubeconfig) {
		t.Fatalf("play got %q and %q, not the resolved target", j.OC, j.Kubeconfig)
	}
}

func TestClusterObjectFindsKubernetesKind(t *testing.T) {
	east := api.Object{Kind: api.OpenShiftCluster, Metadata: api.Metadata{Name: "east"}}
	rt := &runtime{index: map[string]api.Object{east.Identity(): east, "CephCluster/store": {Kind: api.CephCluster, Metadata: api.Metadata{Name: "store"}}}}
	if o, ok := rt.clusterObject("east"); !ok || o.Identity() != "OpenShiftCluster/east" {
		t.Fatalf("got %v %v", o.Identity(), ok)
	}
	if _, ok := rt.clusterObject("store"); ok {
		t.Fatal("a Ceph cluster resolved as a Kubernetes cluster")
	}
}
