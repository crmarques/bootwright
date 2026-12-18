package plan

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// The fresh-context shape of S30: one ArtifactServer serves the inventory
// image and the Agent ISO; the RHEL Machine and the OpenShift node each boot
// their RAM-only inventory before their installation, in one graph.
//
// Proves: MACHINES-33, MACHINES-58, PLAN-6, MACHINES-S30.
func TestInventoryStepsOrderTheFreshContext(t *testing.T) {
	b := resolveSource(t, readSource(t, "testdata/fixtures/baremetal-inventory"))
	for _, scope := range []*api.TargetSet{nil, {Kind: api.OpenShiftCluster, Names: []string{"sno"}}} {
		p, err := Build(b, scope, false)
		if err != nil {
			t.Fatal(err)
		}
		at := map[string]int{}
		steps := map[string]Step{}
		for i, s := range p.Steps {
			at[s.ID], steps[s.ID] = i, s
		}
		before := func(first, then string) {
			t.Helper()
			a, ok := at[first]
			c, found := at[then]
			if !ok || !found || a >= c || !needs(steps, then, first) {
				t.Fatalf("scope %v: %s must precede and be needed by %s", scope, first, then)
			}
		}
		before("ArtifactServer/artifact-server", InventoryID("node-01"))
		before("MachineImage/boot-media", InventoryID("node-01"))
		before(InventoryID("node-01"), "Machine/node-01")
		before("Machine/node-01", "OpenShiftCluster/sno")
		if scope == nil {
			before("ArtifactServer/artifact-server", InventoryID("machine-01"))
			before(InventoryID("machine-01"), "Machine/machine-01")
			if needs(steps, InventoryID("machine-01"), InventoryID("node-01")) || needs(steps, InventoryID("node-01"), InventoryID("machine-01")) {
				t.Fatal("inventory boots of two Machines must stay independent")
			}
		}
		if s := steps[InventoryID("node-01")]; s.Action != "inventory" || s.Object != "Machine/node-01" {
			t.Fatal(s)
		}
	}

	p, err := Inventory(b, []string{"node-01"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range p.Steps {
		ids = append(ids, s.ID)
	}
	if !slices.Contains(ids, InventoryID("node-01")) || !slices.Contains(ids, "ArtifactServer/artifact-server") ||
		slices.Contains(ids, "Machine/node-01") || slices.Contains(ids, "OpenShiftCluster/sno") || slices.Contains(ids, InventoryID("machine-01")) {
		t.Fatal("machine discover must plan the inventory with its prerequisites and nothing it installs", ids)
	}
	for _, s := range p.Steps {
		if s.ID == InventoryID("node-01") && slices.Contains(s.Needs, "Secret/pull-secret") {
			t.Fatal("machine discover must not wait for what only the cluster install needs", s.Needs)
		}
	}
}

func needs(steps map[string]Step, from, to string) bool {
	seen := map[string]bool{}
	var walk func(string) bool
	walk = func(id string) bool {
		if id == to {
			return true
		}
		if seen[id] {
			return false
		}
		seen[id] = true
		return slices.ContainsFunc(steps[id].Needs, walk)
	}
	return from != to && slices.ContainsFunc(steps[from].Needs, walk)
}
