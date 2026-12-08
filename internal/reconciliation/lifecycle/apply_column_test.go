package lifecycle

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

// Each row states its need: a Machine step needs its own Machine off, a
// running step needs each managed Machine it reaches on and a provided one
// nothing, and it lands only where its placement says.
func TestTheApplyColumnStatesEachMachinesNeed(t *testing.T) {
	t.Parallel()
	service, plan := reachFixture(capability.EntryRunning, capability.EntryRunning, false)
	resolver := service.capabilities.(keptResolver)
	resolver[CapabilityBinding{Kind: "Machine", Implementation: "provided-machine-v1"}] = providedReachMachine{}
	resolver[CapabilityBinding{Kind: "CephCluster", Implementation: "ceph-host-v1"}] = powerCephHosts{hosts: []string{"ceph-1", "provided-1"}}
	plan.Blocks = append([]reconciliation.Block{reachBlock("machine-provided-1", "Machine", "provided-machine-v1", "provided-1", reconciliation.StageMachines, nil)}, plan.Blocks...)
	plan = frozenReach(service, plan)
	for id, want := range map[string][]reconciliation.ApplyHost{
		"machine-node-a":     {{Machine: "node-a", Power: reconciliation.PowerOff, Placed: true}},
		"machine-provided-1": {{Machine: "provided-1", Power: reconciliation.PowerNone, Placed: true}},
		"addon": {
			{Machine: "ceph-1", Power: reconciliation.PowerOn}, {Machine: "node-a", Power: reconciliation.PowerOn, Placed: true},
			{Machine: "node-b", Power: reconciliation.PowerOn, Placed: true}, {Machine: "provided-1", Power: reconciliation.PowerNone},
		},
		"signon": {{Machine: "ceph-1", Power: reconciliation.PowerOn, Placed: true}, {Machine: "provided-1", Power: reconciliation.PowerNone, Placed: true}},
	} {
		block, _ := plan.Block(id)
		if column, err := frozenColumn(block); err != nil || !slices.Equal(column, want) {
			t.Errorf("%s froze %v (%v), want %v", id, column, err, want)
		}
	}
}

// A frozen apply block that carries no host column was registered by another
// build; a reader refuses engine.other-build rather than walking again.
func TestAFrozenApplyBlockWithoutItsColumnRefusesAsAnotherBuild(t *testing.T) {
	t.Parallel()
	_, plan := reachFixture(capability.EntryRunning, capability.EntryRunning, false)
	addon, _ := plan.Block("addon")
	addon.Hosts = nil
	for name, read := range map[string]func(reconciliation.Block) ([]string, error){"placement": landsOn, "reach": reachedBy, "start": startedFor} {
		if _, err := read(addon); len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != engineOtherBuild.Code {
			t.Errorf("the %s of a block without its column returned %v", name, err)
		}
	}
}
