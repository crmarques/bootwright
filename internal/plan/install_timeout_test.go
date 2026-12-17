package plan

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestInstallStepOutlastsItsRoundsOnPhysicalNodes(t *testing.T) {
	// Proves: OPENSHIFT-62
	index := map[string]api.Object{"MachineProvider/rack": {Spec: &api.MachineProviderSpec{Baremetal: &api.BaremetalProvider{}}}}
	var nodes []api.OpenShiftNode
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		index["Machine/"+name] = api.Object{Spec: &api.MachineSpec{Hardware: &api.MachineHardware{ProviderRef: "rack"}}}
		nodes = append(nodes, api.OpenShiftNode{Name: name, MachineRef: name})
	}
	g := &graph{index: index}
	small := g.installTimeout(&api.OpenShiftClusterSpec{Nodes: nodes[:3]})
	large := g.installTimeout(&api.OpenShiftClusterSpec{Nodes: nodes})
	if small == large || small == "6h" && large == "6h" {
		t.Fatalf("3 nodes %s and 12 physical nodes %s share one step ceiling", small, large)
	}
	if empty := g.installTimeout(&api.OpenShiftClusterSpec{}); empty != "6h" {
		t.Fatalf("no resolvable node: %s, want the 6h floor", empty)
	}
}
