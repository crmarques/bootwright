package lifecycle

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type offNodes struct{ powerClusterNodes }

func (offNodes) Contract() capability.Contract {
	return capability.Contract{EntryPower: capability.EntryOff}
}

func (c offNodes) Facts(block reconciliation.Block) (Facts, error) { return doubleFacts(c, block) }

func reinstallFixture(ordered bool) (Service, reconciliation.Plan) {
	service, plan := reachFixture(capability.EntryRunning, capability.EntryRunning, false)
	service.capabilities.(keptResolver)[CapabilityBinding{Kind: "OpenShiftCluster", Implementation: "reinstall-v1"}] = offNodes{}
	plan.Blocks = append(plan.Blocks, reachBlock("reinstall", "OpenShiftCluster", "reinstall-v1", "edge-2", reconciliation.StageClusters, nil, "machine-node-a", "machine-node-b"))
	if ordered {
		for index := range plan.Blocks {
			if plan.Blocks[index].ID == "addon" {
				plan.Blocks[index].Dependencies = append(plan.Blocks[index].Dependencies, "reinstall")
			}
		}
		at := slices.IndexFunc(plan.Blocks, func(block reconciliation.Block) bool { return block.ID == "addon" })
		addon := plan.Blocks[at]
		plan.Blocks = append(slices.Delete(plan.Blocks, at, at+1), addon)
	}
	return service, plan
}

// A step that boots its nodes and an add-on that needs them running, in no
// apply order, refuse plan.power-conflict before anything registers;
// ordering the add-on after that step admits the plan.
func TestAnUnorderedOnAndOffApplyNeedRefusesPlanPowerConflict(t *testing.T) {
	t.Parallel()
	service, plan := reinstallFixture(false)
	_, err := service.withApplyColumn(plan, plan)
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != planPowerConflict.Code {
		t.Fatalf("an unordered on and off need froze with %v", reported)
	}
	service, plan = reinstallFixture(true)
	if _, err := service.withApplyColumn(plan, plan); err != nil {
		t.Fatalf("an ordered on and off need refused: %v", diagnostics.Of(err))
	}
}

// The add-on and the sign-on both need ceph-1 running in no apply order;
// two on needs never conflict.
func TestTwoOnApplyNeedsNeverConflict(t *testing.T) {
	t.Parallel()
	service, plan := reachFixture(capability.EntryRunning, capability.EntryRunning, false)
	for _, id := range []string{"addon", "signon"} {
		block, _ := plan.Block(id)
		if started, err := startedFor(block); err != nil || !slices.Contains(started, "ceph-1") {
			t.Fatalf("%s starts %v (%v)", id, started, err)
		}
	}
	if _, err := service.withApplyColumn(plan, plan); err != nil {
		t.Fatalf("two on needs refused: %v", diagnostics.Of(err))
	}
}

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

// A continuation that merges a fresh dependency into a pending step freezes
// that step's column again over the merged order, so the sign-on that now
// waits for the installation reaches its nodes; a step whose edges did not
// merge keeps its frozen column.
func TestAMergedContinuationFreezesTheColumnOfAStepWhoseEdgesMerged(t *testing.T) {
	t.Parallel()
	service, frozen := reachFixture(capability.EntryRunning, capability.EntryRunning, false)
	fresh := frozen
	fresh.Blocks = slices.Clone(frozen.Blocks)
	states := reconciliation.BlockStates{}
	for index, block := range fresh.Blocks {
		if block.ID == "signon" {
			fresh.Blocks[index].Dependencies = []string{"ceph-host", "install"}
			continue
		}
		states[block.ID] = reconciliation.BlockDone
	}
	operation := operationstore.Operation{ID: "op", Verb: reconciliation.Apply, State: reconciliation.OperationFailed}
	proof := service.mergedContinuation(nil, operation, frozen, fresh, states)
	if !proof.proved || proof.edges == nil {
		t.Fatalf("the merged continuation did not prove: %+v", diagnostics.Of(proof.refusal))
	}
	signon, _ := proof.edges.Block("signon")
	if started, err := startedFor(signon); err != nil || !slices.Equal(started, []string{"ceph-1", "node-a", "node-b"}) {
		t.Fatalf("the merged sign-on starts %v (%v)", started, err)
	}
	addon, _ := proof.edges.Block("addon")
	before, _ := frozen.Block("addon")
	if !slices.Equal(*addon.Hosts, *before.Hosts) {
		t.Fatalf("the unmerged add-on moved its column from %v to %v", *before.Hosts, *addon.Hosts)
	}
}

// A lineage freezes each member's column over its own lineage, so a fresh
// plan of the same steps may freeze another column: an input that changes
// no step is still inert.
func TestAColumnAloneNeverUnprovesAnInertUpdate(t *testing.T) {
	t.Parallel()
	_, held := reachFixture(capability.EntryRunning, capability.EntryRunning, false)
	fresh := held
	fresh.Blocks = slices.Clone(held.Blocks)
	for index, block := range fresh.Blocks {
		if block.ID == "addon" {
			fresh.Blocks[index].Hosts = &[]reconciliation.ApplyHost{{Machine: "node-a", Power: reconciliation.PowerNone, Placed: true}}
		}
	}
	if claim := admitInert(held, fresh); claim != claimInert {
		t.Fatalf("a column alone makes the update %q", claim)
	}
}
