package v1alpha1

import (
	"slices"
	"testing"
)

func TestClusterKinds(t *testing.T) {
	for _, k := range Kinds() {
		if k.IsKubernetes() && !k.IsCluster() {
			t.Errorf("%s is Kubernetes but not a cluster kind", k)
		}
	}
	if !slices.Equal(bindingTargetKinds, []Kind{Machine, OpenShiftCluster, CephCluster, Fleet}) || !slices.Equal(kubernetesTargetKinds, []Kind{OpenShiftCluster, Fleet}) {
		t.Fatalf("schema kind lists moved: %v %v", bindingTargetKinds, kubernetesTargetKinds)
	}
	fleet := Run{Target: Object{Kind: Fleet, Metadata: Metadata{Name: "f"}, Spec: &FleetSpec{Hubs: FleetHubs{ActiveClusterRef: "hub"}}}}
	if got := fleet.ClusterIdentity(); got != "OpenShiftCluster/hub" {
		t.Fatalf("Fleet run delivers to %s", got)
	}
	ceph := Run{Target: Object{Kind: CephCluster, Metadata: Metadata{Name: "store"}, Spec: &CephClusterSpec{}}}
	if got := ceph.ClusterIdentity(); got != "CephCluster/store" {
		t.Fatalf("Ceph run delivers to %s", got)
	}
}
