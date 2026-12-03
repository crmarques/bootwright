package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// coveringMachine answers, for the block "machine", the coverage the test
// names, a waiver when its frozen relaxation is retain, and relaxes it as a
// physical erase relaxes its Machine.
type coveringMachine struct {
	machineBinding
	coverage *string
}

func (m coveringMachine) Coverage(block reconciliation.Block) string {
	if block.ID != "machine" {
		return ""
	}
	if block.Relaxation == EraseRetain {
		return reconciliation.CoverageWaived
	}
	return *m.coverage
}

func (coveringMachine) RelaxesMachine(block reconciliation.Block) bool { return block.ID == "machine" }

func (coveringMachine) Relax(_ context.Context, block reconciliation.Block, method string) (Removal, error) {
	return Removal{Description: "remove " + block.Object + " relaxed to " + method, Impacts: []string{method + "-" + block.Object},
		Retains: []string{"the disks of " + block.Object + ", erase waived"}}, nil
}

// needingStep is a host-bound step with the need the test names, whose
// removal is a plain offline effect that proves itself quiescent, as the
// host firewall's removal on a stopped Machine does.
type needingStep struct {
	*retiringTestCapability
	need *string
}

func (s needingStep) RetirementNeed() string { return *s.need }

func (needingStep) RequiresOnlineRemoval(reconciliation.Block) bool { return false }

func (needingStep) Quiescent(context.Context, Probe) (Quiescence, error) {
	return Quiescence{State: Quiescent, Reason: "its own removal takes it back"}, nil
}

// abandoningInstallation offers abandonment of the installation step on its
// Machine, as the provided-Machine enrollment does.
type abandoningInstallation struct{ coveringMachine }

func (abandoningInstallation) AbandonsMachine(block reconciliation.Block) bool {
	return block.ID == "installation"
}

func (abandoningInstallation) Abandon(_ context.Context, block reconciliation.Block) (Removal, error) {
	return Removal{Description: "leave " + block.ID + " in place", Impacts: []string{"abandon " + block.ID}, Retains: []string{"the installation, left in place"}, Consumes: []string{}}, nil
}

func coverageResolver(c *retiringTestCapability, coverage, need *string) boundResolver {
	return boundResolver{
		{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: needingStep{c, need},
		{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}:        abandoningInstallation{coveringMachine{machineBinding{c}, coverage}},
	}
}

func coverageHarness(t *testing.T, coverage, need string) (*harness, *string, *string) {
	t.Helper()
	h, c := retiringHarness(t, hostedDefinitions(), []string{"rhel-01"})
	covers, needs := &coverage, &need
	h.service.capabilities = coverageResolver(c, covers, needs)
	return h, covers, needs
}

// Each host-bound step retires with its host only where the coverage the
// Machine's removal declares meets the need the step declares: the root
// gone for a step that lives on the root, any coverage for one whose host
// the release answers. The plan freezes both facts beside leaves-with.
func TestAHostBoundStepRetiresOnlyWhereItsHostsCoverageMeetsItsNeed(t *testing.T) {
	t.Parallel()
	applied, err := reconciliation.NewPlan(reconciliation.Apply, hostedDefinitions())
	if err != nil {
		t.Fatal(err)
	}
	coverages := []string{reconciliation.CoverageDeleted, reconciliation.CoverageRootErased, reconciliation.CoverageRootCleared, reconciliation.CoverageDataDisks, reconciliation.CoverageWaived}
	for _, need := range []string{reconciliation.NeedRootGone, reconciliation.NeedHostReleased, ""} {
		for _, coverage := range coverages {
			t.Run(need+" over "+coverage, func(t *testing.T) {
				c := &retiringTestCapability{onlineTestCapability: &onlineTestCapability{testCapability: &testCapability{}}, hosts: map[string][]string{"storage": {"rhel-01"}}}
				covers, needs := coverage, need
				preview, err := RemovalPreview(context.Background(), coverageResolver(c, &covers, &needs), applied, nil)
				if err != nil {
					t.Fatal(diagnostics.Of(err))
				}
				retires := need == reconciliation.NeedHostReleased || need == reconciliation.NeedRootGone && reconciliation.RootGone(coverage)
				if got := preview.LeavesWith["storage"]; retires != slices.Equal(got, []string{"machine"}) || !retires && len(got) != 0 {
					t.Fatalf("the step leaves with %v, want retired %t", got, retires)
				}
				machine, _ := preview.Plan.Block("machine")
				storage, _ := preview.Plan.Block("storage")
				if machine.Inverse == nil || machine.Inverse.Covers != coverage {
					t.Fatalf("the Machine step froze %+v, want covers %s", machine.Inverse, coverage)
				}
				if frozen := storage.Inverse; need != "" && (frozen == nil || frozen.Needs != need) || need == "" && frozen != nil && frozen.Needs != "" {
					t.Fatalf("the host-bound step froze %+v, want needs %q", frozen, need)
				}
			})
		}
	}
}

// A continuation whose build computes another coverage than the removal
// froze refuses before any effect, even where leaves-with stays the same.
func TestAContinuationWithMovedCoverageRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	h, covers, _ := coverageHarness(t, reconciliation.CoverageDeleted, reconciliation.NeedHostReleased)
	completeApply(t, h)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeUnknown}}
	requireFired(t, func() error { _, err := destroy(h); return err }())
	registered, _ := durableOperation(t, h)
	if frozen := frozenPlan(t, h, registered.ID); !slices.Equal(leavesWith(frozen)["storage"], []string{"machine"}) {
		t.Fatalf("the removal froze %v", leavesWith(frozen))
	}
	*covers = reconciliation.CoverageRootErased
	calls := len(h.capability.calls)
	_, err := destroy(h)
	if firstCode(err) != "destroy.inverse-moved" || len(h.capability.calls) != calls {
		t.Fatalf("a moved coverage = %v after calls %v", diagnostics.Of(err), h.capability.calls[calls:])
	}
	if reported := diagnostics.Of(err)[0]; !strings.Contains(reported.Message, "machine covers deleted") || !strings.Contains(reported.Message, reconciliation.CoverageRootErased) {
		t.Fatalf("refusal = %+v, want the frozen and computed coverage named", reported)
	}
}

// The forced state of C07-F01's replacement: a root erase fails after the
// step living on that root settled its leaves-with record, and a replacement
// waives the erase. The record is not final, so the replacement plans the
// step again under the waiver and runs its own removal instead of leaving it
// recorded removed; a continuation of the first removal would have run
// nothing it settled.
func TestAReplacementPlansAgainAStepWhoseCoveringEraseFailed(t *testing.T) {
	t.Parallel()
	h, _, _ := coverageHarness(t, reconciliation.CoverageRootErased, reconciliation.NeedRootGone)
	completeApply(t, h)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
	requireFired(t, func() error { _, err := destroy(h); return err }())
	failed, _ := durableOperation(t, h)
	if frozen := leavesWith(frozenPlan(t, h, failed.ID)); !slices.Equal(frozen["storage"], []string{"machine"}) {
		t.Fatalf("the failed removal froze %v", frozen)
	}
	if !retiredDestroys(h)["storage"] {
		t.Fatalf("the failed removal did not settle the step as leaving: %v", h.capability.executions)
	}
	h.capability.mutex.Lock()
	h.capability.executions, h.capability.destroys = nil, nil
	h.capability.mutex.Unlock()
	if _, err := destroyRelaxed(h, map[string]string{"rhel-01": EraseRetain}, reconciliation.AuthorizationDataLoss); err != nil {
		t.Fatalf("the waiving replacement refused: %v", diagnostics.Of(err))
	}
	replacement := currentOperation(t, h)
	if replacement == failed.ID {
		t.Fatal("the waiver continued the removal its plan does not hold")
	}
	plan := frozenPlan(t, h, replacement)
	storage, found := plan.Block("storage")
	if !found || storage.Inverse == nil || len(storage.Inverse.LeavesWith) != 0 || storage.Inverse.Needs != reconciliation.NeedRootGone {
		t.Fatalf("the replacement planned the step as %+v (found %t)", storage.Inverse, found)
	}
	if machine, _ := plan.Block("machine"); machine.Inverse == nil || machine.Inverse.Covers != reconciliation.CoverageWaived {
		t.Fatalf("the replacement froze the Machine step as %+v", machine.Inverse)
	}
	if ran, retired := retiredDestroys(h), slices.Contains(h.capability.destroys, "storage"); !retired || ran["storage"] {
		t.Fatalf("the replacement ran the step %t, retired %v", retired, ran)
	}
}

// A replacement whose Machine still covers what the failed removal froze
// retires the reopened step with its host again, behind the remaining Machine
// step it followed through the done installation, so it takes nothing back
// on its own.
func TestAnUnchangedReplacementRetiresTheReopenedStepWithItsHostAgain(t *testing.T) {
	t.Parallel()
	h, _, _ := coverageHarness(t, reconciliation.CoverageRootErased, reconciliation.NeedRootGone)
	completeApply(t, h)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
	requireFired(t, func() error { _, err := destroy(h); return err }())
	failed, _ := durableOperation(t, h)
	h.capability.mutex.Lock()
	h.capability.executions, h.capability.destroys = nil, nil
	h.capability.mutex.Unlock()
	result, err := destroy(h)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the replacement = %+v (%v)", result.Receipt, diagnostics.Of(err))
	}
	replacement := currentOperation(t, h)
	if replacement == failed.ID {
		t.Fatal("a failed removal was continued")
	}
	if frozen := leavesWith(frozenPlan(t, h, replacement)); !slices.Equal(frozen["storage"], []string{"machine"}) {
		t.Fatalf("the replacement froze %v", frozen)
	}
	if !retiredDestroys(h)["storage"] || slices.Contains(h.capability.destroys, "installation") {
		t.Fatalf("the replacement ran %v, retired %v", h.capability.destroys, retiredDestroys(h))
	}
}

// An abandonment of a Machine whose root the removal keeps refuses while a
// step that cannot be abandoned and that its host's release retires still
// takes back what it placed there; the destroy without it is admitted, and
// a removal that erases the root, or keeps no root because it covers
// nothing, as a provided Machine's does, admits the abandonment.
func TestAnAbandonmentOfAHostARetainedStepStillNeedsRefuses(t *testing.T) {
	t.Parallel()
	h, covers, _ := coverageHarness(t, reconciliation.CoverageDataDisks, reconciliation.NeedHostReleased)
	completeApply(t, h)
	abandon := map[string]string{"rhel-01": Abandon}
	_, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Relaxations: abandon})
	if firstCode(err) != "destroy.abandon-unsafe" {
		t.Fatalf("an unsafe abandonment = %v", diagnostics.Of(err))
	}
	if reported := diagnostics.Of(err)[0]; !strings.Contains(reported.Message, "storage") || !strings.Contains(reported.Remediation, "without --authorize abandon=rhel-01") {
		t.Fatalf("refusal = %+v, want the step and the exit named", reported)
	}
	if _, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy}); err != nil {
		t.Fatalf("the destroy the remedy names refused: %v", diagnostics.Of(err))
	}
	for _, coverage := range []string{reconciliation.CoverageRootErased, ""} {
		*covers = coverage
		if _, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Relaxations: abandon}); err != nil {
			t.Fatalf("an abandonment beside coverage %q refused: %v", coverage, diagnostics.Of(err))
		}
	}
}

func retiredDestroys(h *harness) map[string]bool {
	h.capability.mutex.Lock()
	defer h.capability.mutex.Unlock()
	retired := map[string]bool{}
	for _, execution := range h.capability.executions {
		if execution.Block.ID == "storage" {
			retired["storage"] = execution.RetiredWithHosts
		}
	}
	return retired
}
