package plan

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: OBJECTS-31, OBJECTS-32, MACHINES-26, CEPH-70, OPENSHIFT-47
func TestEquivalentIntent(t *testing.T) {
	before, after := example(t, "cloud-platform"), example(t, "cloud-platform")
	const machine, ceph, cluster = "Machine/ceph-dc1-01", "CephCluster/ceph-stretch", "OpenShiftCluster/ocp-east"
	m := specOf[api.MachineSpec](t, after, machine)
	slices.Reverse(m.Hardware.DataDisks)
	c := specOf[api.CephClusterSpec](t, after, ceph)
	slices.Reverse(c.Orchestration.Services)
	slices.Reverse(c.Orchestration.ServiceSecrets)
	slices.Reverse(c.Topology.Hosts)
	endpoints := specOf[api.OpenShiftClusterSpec](t, after, cluster).Install.Endpoints
	endpoints.API.Source = &api.OpenShiftEndpointSource{Type: "installer"}
	internal := *endpoints.API
	endpoints.APIInternal = &internal
	old, next := mustBuild(t, before), mustBuild(t, after)
	for i, s := range old.Steps {
		if n := next.Steps[i]; n.ID != s.ID || n.Request != s.Request || n.Immutable != s.Immutable || n.Initial != s.Initial {
			t.Errorf("%s changed for equivalent inputs", s.ID)
		}
	}
	for _, id := range []string{machine, ceph, cluster} {
		if changes := Explain(before, after, id); len(changes) > 0 {
			t.Errorf("%s: unexpected changes %v", id, changes)
		}
	}
	endpoints.API.Address = "192.0.2.117"
	if changes := Explain(before, after, cluster); len(changes) == 0 || changes[0].Fields[0].Class != ClassImmutable {
		t.Fatal("lost immutable endpoint change", changes)
	}
}
