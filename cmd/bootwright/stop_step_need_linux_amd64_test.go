//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// stopStepNeedConflicts names each stop step of a frozen removal that stops a
// Machine a step needs `on` while the frozen order does not put that step
// first, unless the step follows the stop step and the destroy's entry proof
// already reads that Machine off, so the step starts it itself either way.
func stopStepNeedConflicts(t *testing.T, resolver lifecycle.CapabilityResolver, applied, removal reconciliation.Plan) []string {
	t.Helper()
	entry, err := lifecycle.ContractEntry(context.Background(), resolver, applied, removal)
	if err != nil {
		t.Fatalf("the entry set refuses: %v", diagnostics.Of(err))
	}
	after := map[string]map[string]bool{}
	var follows func(string) map[string]bool
	follows = func(id string) map[string]bool {
		if known, found := after[id]; found {
			return known
		}
		reach := map[string]bool{}
		after[id] = reach
		block, _ := removal.Block(id)
		for _, dependency := range block.Dependencies {
			reach[dependency] = true
			for earlier := range follows(dependency) {
				reach[earlier] = true
			}
		}
		return reach
	}
	var conflicts []string
	for _, gate := range removal.Blocks {
		if !reconciliation.IsStopGate(gate.BlockDefinition) {
			continue
		}
		members, err := reconciliation.StopGateMembers(gate.BlockDefinition)
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range removal.Blocks {
			if step.Inverse == nil {
				continue
			}
			for _, need := range step.Inverse.Hosts {
				if need.Power != reconciliation.PowerOn || !slices.Contains(members.Machines, need.Machine) || follows(gate.ID)[step.ID] {
					continue
				}
				if follows(step.ID)[gate.ID] && slices.Contains(entry.Destroy, need.Machine) {
					continue
				}
				conflicts = append(conflicts, gate.ID+" stops Machine/"+need.Machine+", which "+step.ID+" needs on")
			}
		}
	}
	return conflicts
}

// No stop step of any example's whole removal, plainly or under any relaxation
// arm, stops a Machine before or beside a step that needs it running, except a
// Machine the entry proof already reads off, which that step starts itself.
func TestNoStopStepStopsAMachineARunningStepStillNeeds(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	checked := 0
	for _, planned := range plannedCorpus(t) {
		applied := planned.plan.Plan
		for arm, relaxations := range removalArms(resolver, applied) {
			preview, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, relaxations)
			if err != nil {
				t.Errorf("%s: the %s removal refuses: %v", planned.name, arm, diagnostics.Of(err))
				continue
			}
			for _, conflict := range stopStepNeedConflicts(t, resolver, applied, preview.Plan) {
				t.Errorf("%s: the %s removal: %s", planned.name, arm, conflict)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("no example removal was checked")
	}
}
