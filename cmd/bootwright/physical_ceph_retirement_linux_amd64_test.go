//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
)

func TestPhysicalCephRetirementGraphOrdersEraseBeforeProofAndClaimRelease(t *testing.T) {
	t.Parallel()
	plan := physicalCephRetirementPlan(t, false)
	policy := ceph.PhysicalRetirementBlockID("ceph-lab")
	for _, machine := range []string{"metal-01", "metal-02", "metal-03"} {
		chain := []string{baremetal.BlockID(machine), policy, physicalerase.EraseBlockID(machine), installation.BlockID(machine), ceph.HostBlockID("ceph-lab", machine), ceph.ClusterBlockID("ceph-lab")}
		for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
			ordered := plan
			if verb == reconciliation.Destroy {
				var err error
				ordered, err = plan.Inverse()
				if err != nil {
					t.Fatal(err)
				}
			}
			for index := 1; index < len(chain); index++ {
				parent, child := chain[index-1], chain[index]
				if verb == reconciliation.Destroy {
					parent, child = child, parent
				}
				if !physicalCephAncestors(ordered, child)[parent] {
					t.Fatalf("%s lacks %s before %s", verb, parent, child)
				}
			}
		}
	}
}

func physicalCephRetirementPlan(t *testing.T, omitted bool) reconciliation.Plan {
	t.Helper()
	sources := exampleDirectory(t, "physical-3-nodes-ceph")
	if omitted {
		edits := []exampleEdit{}
		for number := 1; number <= 3; number++ {
			path := fmt.Sprintf("infra/machines/metal-%02d.yaml", number)
			edits = append(edits, exampleEdit{path, "      onRemoval: logicalOverwrite\n", ""}, exampleEdit{path, "        onRemoval: metadataClear\n", ""})
		}
		sources = editedExample(t, "physical-3-nodes-ceph", edits...)
	}
	return physicalCephPlanOf(t, sources)
}

func physicalCephPlanOf(t *testing.T, sources desiredstate.Sources) reconciliation.Plan {
	t.Helper()
	state, _ := compileAcceptance(t, sources)
	plan, err := reconciliation.NewPlan(reconciliation.Apply, productionDefinitions(t, state, "physical-3-nodes-ceph"))
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func physicalCephAncestors(plan reconciliation.Plan, id string) map[string]bool {
	wanted := map[string]bool{}
	visit := func(string) {}
	visit = func(next string) {
		block, _ := plan.Block(next)
		for _, dependency := range block.Dependencies {
			if !wanted[dependency] {
				wanted[dependency] = true
				visit(dependency)
			}
		}
	}
	visit(id)
	return wanted
}

func TestPhysicalCephUnstartedPoliciesNeverSelectDiskEffects(t *testing.T) {
	t.Parallel()
	plan := physicalCephRetirementPlan(t, false)
	for _, claimsStarted := range []bool{false, true} {
		states := map[string]reconciliation.BlockState{}
		if claimsStarted {
			for id := range physicalCephAncestors(plan, ceph.PhysicalRetirementBlockID("ceph-lab")) {
				states[id] = reconciliation.BlockDone
			}
		}
		inverse, err := reconciliation.OwnedSubset(plan, states).Inverse()
		if err != nil {
			t.Fatal(err)
		}
		for _, block := range inverse.Blocks {
			if block.Implementation == physicalerase.EraseImplementation || block.Implementation == installation.Implementation || strings.HasPrefix(block.Implementation, "storage-ceph") {
				t.Fatalf("unstarted policy selected a disk effect: %s", block.ID)
			}
		}
	}
}

func TestPhysicalCephPartialApplyCanReleaseUnusedClaimsWithoutErasing(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"before-erase-policy", "after-erase-policy", "omitted-erase-policy"} {
		t.Run(phase, func(t *testing.T) {
			plan := physicalCephRetirementPlan(t, phase == "omitted-erase-policy")
			policy, _ := plan.Block(ceph.PhysicalRetirementBlockID("ceph-lab"))
			states := map[string]reconciliation.BlockState{policy.ID: reconciliation.BlockDone}
			for id := range physicalCephAncestors(plan, policy.ID) {
				states[id] = reconciliation.BlockDone
			}
			if phase == "after-erase-policy" {
				for _, block := range plan.Blocks {
					if block.Implementation == physicalerase.EraseImplementation {
						states[block.ID] = reconciliation.BlockDone
						for id := range physicalCephAncestors(plan, block.ID) {
							states[id] = reconciliation.BlockDone
						}
					}
				}
			}
			owned := reconciliation.OwnedSubset(plan, states)
			inverse, err := owned.Inverse()
			if err != nil {
				t.Fatal(err)
			}
			for _, block := range inverse.Blocks {
				if block.Implementation == installation.Implementation || block.Implementation == ceph.Implementation || block.Implementation == ceph.HostImplementation {
					t.Fatalf("unstarted install or storage block was selected for removal: %s", block.ID)
				}
			}
			execution := physicalCephUnstartedExecution(t, plan, inverse, states, policy)
			capability := ceph.NewPhysicalRetirement().WithProofs(cephDependencyProofs{}).WithUninstalledProofs(physicalerase.PhysicalEraseUnstarted).
				WithErasureProofs(func(reconciliation.Block, lifecycle.BlockEvidence, string) (ceph.PhysicalErasure, bool, error) {
					t.Fatal("unstarted physical installation consulted an erase receipt")
					return ceph.PhysicalErasure{}, false, nil
				})
			result, err := capability.Destroy(context.Background(), execution)
			var proof ceph.PhysicalRetirementEvidence
			if err != nil || json.Unmarshal(result.Evidence, &proof) != nil || !proof.Retired || len(proof.Receipts) != 3 {
				t.Fatalf("partial apply cleanup refused: %s %+v", result.Evidence, diagnostics.Of(err))
			}
			for _, receipt := range proof.Receipts {
				if !receipt.RetainedWithoutInstall || receipt.Block != "" || receipt.Digest != "" || receipt.Request != "" {
					t.Fatal("unused claim release claimed disk erasure", receipt)
				}
			}
		})
	}
}

func physicalCephUnstartedExecution(t *testing.T, plan, inverse reconciliation.Plan, states map[string]reconciliation.BlockState, policy reconciliation.Block) lifecycle.Execution {
	t.Helper()
	execution := lifecycle.Execution{ApplyOperation: "apply-original", Operation: "remove-original", Block: policy}
	for _, block := range plan.Blocks {
		state := states[block.ID]
		if state == "" {
			state = reconciliation.BlockPending
		}
		original := lifecycle.BlockEvidence{Kind: block.Kind, Object: block.Object, Implementation: block.Implementation, Verb: reconciliation.Apply, State: state, Block: block}
		if block.Implementation == baremetal.Implementation {
			request, err := baremetal.DecodeRequest(block.Request)
			if err != nil {
				t.Fatal(err)
			}
			original.Evidence, _ = json.Marshal(baremetal.Evidence{Addresses: request.Addresses(), UUID: "11111111-1111-4111-8111-111111111111", Power: "On", Postcondition: true, Request: block.RequestDigest})
			execution.ApplyProved = append(execution.ApplyProved, original)
		}
		if block.Implementation == physicalerase.EraseImplementation && state == reconciliation.BlockDone {
			original.Evidence, _ = json.Marshal(physicalerase.EraseEvidence{Version: physicalerase.EraseImplementation, Request: block.RequestDigest, Prepared: true})
			removed := original
			removed.Block, _ = inverse.Block(block.ID)
			removed.Verb = reconciliation.Destroy
			removed.Evidence, _ = json.Marshal(physicalerase.EraseEvidence{Version: physicalerase.EraseImplementation, Request: block.RequestDigest, Prepared: true, Removed: true, Retained: true})
			execution.RemovalProved = append(execution.RemovalProved, lifecycle.RemovalEvidence{Applied: original, Removed: removed})
		}
		if physicalCephAncestors(plan, block.ID)[policy.ID] {
			execution.OriginalRemovalDependents = append(execution.OriginalRemovalDependents, original)
		}
	}
	for _, proof := range execution.OriginalRemovalDependents {
		if proof.Block.ID == ceph.ClusterBlockID("ceph-lab") && proof.State != reconciliation.BlockPending {
			t.Fatal("partial apply fixture started Ceph")
		}
	}
	if slices.ContainsFunc(execution.ApplyProved, func(proof lifecycle.BlockEvidence) bool {
		return proof.Kind != string(api.Machine) || !strings.HasPrefix(proof.Block.ID, "machine-")
	}) {
		t.Fatal("partial apply fixture invented original Machine evidence")
	}
	return execution
}

func TestPhysicalCephRetirementPassesOverAWaivedEraseAndNoOtherRetention(t *testing.T) {
	t.Parallel()
	for _, relaxation := range []string{lifecycle.EraseRetain, ""} {
		t.Run("relaxation "+relaxation, func(t *testing.T) {
			plan := physicalCephRetirementPlan(t, false)
			policy, _ := plan.Block(ceph.PhysicalRetirementBlockID("ceph-lab"))
			states := map[string]reconciliation.BlockState{policy.ID: reconciliation.BlockDone}
			for _, block := range plan.Blocks {
				if block.Implementation != physicalerase.EraseImplementation && block.Implementation != installation.Implementation {
					continue
				}
				states[block.ID] = reconciliation.BlockDone
				for id := range physicalCephAncestors(plan, block.ID) {
					states[id] = reconciliation.BlockDone
				}
			}
			inverse, err := reconciliation.OwnedSubset(plan, states).Inverse()
			if err != nil {
				t.Fatal(err)
			}
			execution := physicalCephUnstartedExecution(t, plan, inverse, states, policy)
			for index := range execution.RemovalProved {
				execution.RemovalProved[index].Removed.Block.Relaxation = relaxation
			}
			capability := ceph.NewPhysicalRetirement().WithProofs(cephDependencyProofs{}).WithErasureProofs(physicalCephEraseProof).WithUninstalledProofs(physicalerase.PhysicalEraseUnstarted)
			result, err := capability.Destroy(context.Background(), execution)
			if relaxation == "" {
				if reported := diagnostics.Of(err); len(reported) != 1 || !strings.Contains(reported[0].Message, "physical erase evidence does not prove this operation") {
					t.Fatalf("a retention of a started installation counted as its erase: %+v", reported)
				}
				return
			}
			var proof ceph.PhysicalRetirementEvidence
			if err != nil || json.Unmarshal(result.Evidence, &proof) != nil || !proof.Retired || len(proof.Receipts) != 3 {
				t.Fatalf("retirement over a waived erase refused: %s %+v", result.Evidence, diagnostics.Of(err))
			}
			for _, receipt := range proof.Receipts {
				if receipt.RetainedWithoutInstall || receipt.Block != physicalerase.EraseBlockID(receipt.Machine) || receipt.Digest == "" {
					t.Fatalf("the waived erase retired as %+v", receipt)
				}
			}
		})
	}
}

// B2066: a waived root erase on a root-erased Ceph host keeps that root, and
// the Ceph steps take their state off it, so the cluster retires with its
// hosts, the waived erase among its witnesses, where it refused
// ceph.hosts-survive before any effect.
func TestAWaivedRootEraseRetiresAPhysicalCephClusterWithItsHosts(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	applied := physicalCephRetirementPlan(t, false)
	cluster, waived := ceph.ClusterBlockID("ceph-lab"), "metal-01"
	for _, relaxations := range []map[string]string{nil, {waived: lifecycle.EraseRetain}} {
		preview, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, relaxations)
		if err != nil {
			t.Fatalf("the removal %v refuses: %v", relaxations, diagnostics.Of(err))
		}
		erase, _ := preview.Plan.Block(physicalerase.EraseBlockID(waived))
		covers := reconciliation.CoverageRootErased
		if relaxations != nil {
			covers = reconciliation.CoverageWaived
		}
		if erase.Inverse == nil || erase.Inverse.Covers != covers {
			t.Fatalf("the erase of %s froze %+v, want covers %s", waived, erase.Inverse, covers)
		}
		if leaves := preview.LeavesWith[cluster]; !slices.Contains(leaves, physicalerase.EraseBlockID(waived)) || !slices.Contains(preview.Retired, cluster) {
			t.Fatalf("under %v the cluster leaves with %v (retired %v), want the erase of %s among its witnesses", relaxations, leaves, preview.Retired, waived)
		}
	}
}

// OD37: a physical cluster applied before WP1.4 with an OSD disk no erase
// covers freezes erase=<m>:retain as a waiver of that host's part of the
// physical retirement, naming each disk that keeps Ceph data, and retires
// with its hosts; a host whose disks the erase covers offers no such part.
func TestAWaivedCephDiskLetsAPhysicalClusterRetireOnReachableHosts(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	applied := physicalCephPlanOf(t, editedExample(t, "physical-3-nodes-ceph", exampleEdit{"infra/machines/metal-01.yaml", "        onRemoval: metadataClear\n", ""}))
	policy, cluster := ceph.PhysicalRetirementBlockID("ceph-lab"), ceph.ClusterBlockID("ceph-lab")
	preview, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, map[string]string{"metal-01": lifecycle.EraseRetain})
	if err != nil {
		t.Fatalf("the waiver refuses: %v", diagnostics.Of(err))
	}
	block, _ := preview.Plan.Block(policy)
	request, err := ceph.DecodePhysicalRetirementRequest(block.Request)
	if err != nil {
		t.Fatal(err)
	}
	host := request.Hosts[slices.IndexFunc(request.Hosts, func(host ceph.PhysicalRetirementHost) bool { return host.Machine == "metal-01" })]
	if block.Inverse == nil || !slices.Equal(block.Inverse.Relaxed, []reconciliation.RelaxedLocus{{Machine: "metal-01", Method: lifecycle.EraseRetain}}) ||
		!slices.Contains(block.Consumes, reconciliation.AuthorizationDataLoss) || len(host.Devices) == 0 {
		t.Fatalf("the physical retirement froze %+v, consumes %v", block.Inverse, block.Consumes)
	}
	for _, device := range host.Devices {
		if !slices.Contains(block.Impacts, lifecycle.KeepsCephDataImpact+" metal-01 "+device.Path) {
			t.Fatalf("the waiver's impacts %v do not name %s", block.Impacts, device.Path)
		}
		if !slices.ContainsFunc(block.Inverse.Effects, func(effect reconciliation.LocatedEffect) bool {
			location, err := reconciliation.ParseLocation(effect.Location)
			return err == nil && location.Machine == "metal-01" && location.Part == reconciliation.MachineDisk && effect.Class == reconciliation.EffectData &&
				strings.Contains(effect.Object, device.Path) && effect.Disposition.Kind == reconciliation.DispositionRetained && effect.Disposition.Reason == reconciliation.RetainedOperatorWaiver
		}) {
			t.Fatalf("the waiver froze the effects %+v, none retaining the Ceph data on %s by the operator's waiver", block.Inverse.Effects, device.Path)
		}
	}
	if !slices.Contains(preview.Retired, cluster) || !slices.Contains(preview.LeavesWith[cluster], physicalerase.EraseBlockID("metal-01")) {
		t.Fatalf("the waived cluster leaves with %v (retired %v)", preview.LeavesWith[cluster], preview.Retired)
	}
	covered, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, map[string]string{"metal-02": lifecycle.EraseRetain})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if block, _ := covered.Plan.Block(policy); block.Inverse != nil && len(block.Inverse.Relaxed) != 0 {
		t.Fatalf("a host whose disks the erase covers froze %+v", block.Inverse.Relaxed)
	}
}

// A waived disk is never an erase: a plan whose every Ceph root is kept and
// every OSD disk is waived frees its hosts with nothing erased, so the steps
// that need the hosts released leave and none of them states an erase.
func TestAFullyWaivedPhysicalClusterReleasesItsHostsWithNothingErased(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	var edits []exampleEdit
	waived := map[string]string{}
	for _, machine := range []string{"metal-01", "metal-02", "metal-03"} {
		edits = append(edits, exampleEdit{"infra/machines/" + machine + ".yaml", "        onRemoval: metadataClear\n", ""}, exampleEdit{"infra/machines/" + machine + ".yaml", "      onRemoval: logicalOverwrite\n", ""})
		waived[machine] = lifecycle.EraseRetain
	}
	applied := physicalCephPlanOf(t, editedExample(t, "physical-3-nodes-ceph", edits...))
	preview, err := lifecycle.RemovalPreview(context.Background(), resolver, applied, waived)
	if err != nil {
		t.Fatalf("the waivers refuse: %v", diagnostics.Of(err))
	}
	released := 0
	for _, block := range preview.Plan.Blocks {
		if block.Inverse == nil || block.Inverse.Needs != reconciliation.NeedHostReleased {
			continue
		}
		if released++; block.Inverse.OnReleased != reconciliation.OnReleasedLeaves {
			t.Errorf("the step %s needs its hosts released with every disk waived and states %q, want %q", block.ID, block.Inverse.OnReleased, reconciliation.OnReleasedLeaves)
		}
	}
	if released == 0 {
		t.Fatal("no step needs its hosts released")
	}
}
