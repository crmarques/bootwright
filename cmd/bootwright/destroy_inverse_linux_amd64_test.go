//go:build linux && amd64

package main

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// removalArms are the relaxations a removal may be planned under, each the
// machines whose blocks the composed capabilities relax or abandon.
func removalArms(resolver lifecycle.CapabilityResolver, applied reconciliation.Plan) map[string]map[string]string {
	arms := map[string]map[string]string{"plain": nil}
	for _, block := range applied.Blocks {
		capability, ok := resolver.Resolve(block.Kind, block.Implementation)
		if !ok {
			continue
		}
		if relaxer, relaxes := capability.(lifecycle.RemovalRelaxer); relaxes && relaxer.RelaxesMachine(block) {
			for _, method := range relaxationsThatChange(block) {
				if arms[method] == nil {
					arms[method] = map[string]string{}
				}
				arms[method][block.Object] = method
			}
		}
		if abandoner, abandons := capability.(lifecycle.RemovalAbandoner); abandons && abandoner.AbandonsMachine(block) {
			if arms[lifecycle.Abandon] == nil {
				arms[lifecycle.Abandon] = map[string]string{}
			}
			arms[lifecycle.Abandon][block.Object] = lifecycle.Abandon
		}
	}
	return arms
}

// relaxationsThatChange are the erase relaxations that change one relaxable
// erase: retain always, metadataClear only while some target erases more.
func relaxationsThatChange(block reconciliation.Block) []string {
	methods := []string{lifecycle.EraseRetain}
	request, err := physicalerase.DecodeEraseRequest(block.Request)
	if err != nil || slices.ContainsFunc(request.Targets, func(target physicalerase.EraseTarget) bool { return target.Method != physicalerase.EraseMetadataClear }) {
		methods = append(methods, lifecycle.EraseMetadataClear)
	}
	return methods
}

// TestEveryExampleRemovalStepStatesItsInverse is the step-pairing guard: every
// example's apply plan, removed whole through this build's composition, plainly
// and under each erase relaxation and abandonment its capabilities offer (every
// abandonable step is a provided Machine's, whose abandonment never refuses
// destroy.abandon-unsafe, so that arm plans too),
// freezes a removal whose every step states an effect, what it keeps, the steps
// it leaves with or why it has nothing to take back, and whose frozen
// leaves-with answer is the one the removal phases compute from it. An arm
// relaxes only the Machines whose erase it changes, so every arm plans.
func TestEveryExampleRemovalStepStatesItsInverse(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	retired, exercised := 0, map[string]bool{}
	for _, planned := range plannedCorpus(t) {
		applied := planned.plan.Plan
		for arm, relaxations := range removalArms(resolver, applied) {
			preview, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, relaxations)
			if err != nil {
				t.Errorf("%s: the %s removal refuses: %v", planned.name, arm, diagnostics.Of(err))
				continue
			}
			removal, computed := preview.Plan, preview.LeavesWith
			exercised[arm] = true
			frozen := map[string][]string{}
			for _, block := range removal.Blocks {
				if len(block.Impacts) == 0 && !block.Inverse.Stated() {
					t.Errorf("%s: the %s removal step %s (%s) states no inverse", planned.name, arm, block.ID, block.Implementation)
				}
				if block.Inverse != nil && len(block.Inverse.LeavesWith) != 0 {
					frozen[block.ID] = block.Inverse.LeavesWith
				}
			}
			if !maps.EqualFunc(frozen, computed, slices.Equal[[]string]) {
				t.Errorf("%s: the %s removal froze leaves-with %v, and its phases compute %v", planned.name, arm, frozen, computed)
			}
			if arm == "plain" {
				retired += len(frozen)
			}
		}
	}
	if retired == 0 {
		t.Fatal("no example removal freezes a step that leaves with its hosts, so the guard compares nothing")
	}
	for _, arm := range []string{"plain", lifecycle.EraseRetain, lifecycle.EraseMetadataClear, lifecycle.Abandon} {
		if !exercised[arm] {
			t.Errorf("no example plans its removal under %s", arm)
		}
	}
}

// env-ha-shape's metadataClear arm relaxes only the Machines whose erase still
// overwrites more than metadata, and plans; relaxing every relaxable Machine,
// as the arm once did, is refused erase.relaxation-inapplicable.
func TestTheMetadataClearArmRelaxesOnlyMachinesItChanges(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	corpus := plannedCorpus(t)
	index := slices.IndexFunc(corpus, func(p plannedExample) bool { return p.name == "env-ha-shape" })
	if index < 0 {
		t.Fatal("env-ha-shape does not plan")
	}
	applied := corpus[index].plan.Plan
	every := map[string]string{}
	for _, block := range applied.Blocks {
		capability, _ := resolver.Resolve(block.Kind, block.Implementation)
		if relaxer, relaxes := capability.(lifecycle.RemovalRelaxer); relaxes && relaxer.RelaxesMachine(block) {
			every[block.Object] = lifecycle.EraseMetadataClear
		}
	}
	arm := removalArms(resolver, applied)[lifecycle.EraseMetadataClear]
	if len(every) == 0 || len(arm) == len(every) {
		t.Fatalf("env-ha-shape relaxes %v, and its metadataClear arm %v", every, arm)
	}
	if _, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, arm); err != nil {
		t.Fatalf("the arm refuses: %v", diagnostics.Of(err))
	}
	if _, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, every); !slices.Contains(refusalCodes(err), "erase.relaxation-inapplicable") {
		t.Fatalf("relaxing every Machine answers %v", refusalCodes(err))
	}
}

// actingRemovals are the removals that do work of their own even while they
// retire with their hosts: the Ceph core's manager round and tiebreaker
// teardown, the sign-on's retirement record, the Ceph host's retained-root
// cleanup and the installation's unregistration.
var actingRemovals = []string{"storage-ceph-core-v1", "storage-ceph-signon-v1", "storage-ceph-host-v1", "os-install-anaconda-v1"}

// TestARemovalThatActsNeverDeclaresNoAction holds every corpus block's
// removal: one in actingRemovals never declares no action, and one that does
// has no impact, removes no effect it declares, offers no relaxation or
// abandonment, and its Destroy, retired with its hosts or not, starts no
// runner.
func TestARemovalThatActsNeverDeclaresNoAction(t *testing.T) {
	t.Parallel()
	var calls []string
	resolver := buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), recordedRuns{calls: &calls}, exampleMediaRecords{})
	declared, acting := map[string]bool{}, map[string]bool{}
	for _, planned := range plannedCorpus(t) {
		for _, block := range planned.plan.Plan.Blocks {
			capability, ok := resolver.Resolve(block.Kind, block.Implementation)
			if !ok {
				continue
			}
			removal, err := capability.Removal(context.Background(), block)
			if err != nil {
				t.Fatalf("%s: %s: %v", planned.name, block.ID, err)
			}
			if slices.Contains(actingRemovals, block.Implementation) {
				acting[block.Implementation] = true
				if removal.TakesNoAction {
					t.Errorf("%s: the acting removal %s (%s) declares no action", planned.name, block.ID, block.Implementation)
				}
				continue
			}
			if !removal.TakesNoAction {
				continue
			}
			declared[block.Implementation] = true
			_, relaxes := capability.(lifecycle.RemovalRelaxer)
			_, abandons := capability.(lifecycle.RemovalAbandoner)
			if len(removal.Impacts) != 0 || relaxes || abandons || slices.ContainsFunc(removal.Effects, func(effect reconciliation.LocatedEffect) bool {
				return effect.Disposition.Kind == reconciliation.DispositionRemoved
			}) {
				t.Errorf("%s: the declared removal %s (%s) acts: %+v", planned.name, block.ID, block.Implementation, removal)
			}
			for _, retired := range []bool{false, true} {
				calls = nil
				frozen := block
				frozen.Inverse = &reconciliation.Inverse{Basis: reconciliation.BasisDeclared}
				if _, err := capability.Destroy(context.Background(), lifecycle.Execution{Context: "alpha", Operation: "op-1", Attempt: 1, Block: frozen, RetiredWithHosts: retired}); err == nil || len(calls) != 0 {
					t.Errorf("%s: the declared removal %s (%s) ran %v and answered %v", planned.name, block.ID, block.Implementation, calls, err)
				}
			}
		}
	}
	for _, implementation := range actingRemovals {
		if !acting[implementation] {
			t.Errorf("no corpus input plans %s, so its row holds nothing", implementation)
		}
	}
	for _, implementation := range []string{"machine-baremetal-v1", "machine-hardware-v1", "storage-ceph-image-v1", "os-provided-time-v1", "os-provided-update-v1", "os-provided-registration-v1", "os-provided-hostname-v1", "os-host-firewall-v1"} {
		if !declared[implementation] {
			t.Errorf("no corpus block of %s declares no action", implementation)
		}
	}
}
