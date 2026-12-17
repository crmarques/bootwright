package v1alpha1

import (
	"slices"
	"testing"
)

// Proves: PLAN-9
func TestMemberMachines(t *testing.T) {
	os := OpenShiftClusterSpec{Nodes: []OpenShiftNode{{MachineRef: "n-3"}, {MachineRef: "n-1"}, {MachineRef: "n-2"}}}
	if got := os.MemberMachines(); !slices.Equal(got, []string{"n-3", "n-1", "n-2"}) {
		t.Errorf("OpenShift members = %v", got)
	}
	var ceph CephClusterSpec
	ceph.Topology.BootstrapMachineRef = "c-2"
	ceph.Topology.Hosts = []CephHost{{MachineRef: "c-2", Labels: []string{"osd"}}, {MachineRef: "c-1"}}
	if got := ceph.MemberMachines(); !slices.Equal(got, []string{"c-2", "c-1"}) {
		t.Errorf("Ceph members = %v", got)
	}
	if got := (CephClusterSpec{}).MemberMachines(); got == nil || len(got) != 0 {
		t.Errorf("empty Ceph members = %#v", got)
	}
}

func TestOnlyClusterKindsHaveMemberMachines(t *testing.T) {
	var got []Kind
	for _, k := range Kinds() {
		if k.HasMemberMachines() {
			got = append(got, k)
		}
	}
	if want := []Kind{CephCluster, OpenShiftCluster}; !slices.Equal(got, want) {
		t.Errorf("kinds with members = %v, want %v", got, want)
	}
}
