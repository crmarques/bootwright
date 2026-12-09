package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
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

func (coveringMachine) Loci(block reconciliation.Block) []Locus {
	return machineLocus(block, block.ID == "machine", eraseRelaxations...)
}

func (coveringMachine) Relax(_ context.Context, block reconciliation.Block, method, _ string) (Removal, error) {
	return Removal{Description: "remove " + block.Object + " relaxed to " + method, Impacts: []string{method + "-" + block.Object},
		Effects: keptEffects("the disks of " + block.Object + ", erase waived")}, nil
}

// needingStep is a host-bound step with the need the test names, whose
// removal is a plain offline effect that proves itself quiescent, as the
// host firewall's removal on a stopped Machine does.
type needingStep struct {
	*retiringTestCapability
	need *string
}

func (s needingStep) Contract() capability.Contract {
	contract := s.retiringTestCapability.Contract()
	contract.RetirementNeed = *s.need
	return contract
}

func (needingStep) requiresOnlineRemoval(reconciliation.Block) bool { return false }

func (needingStep) Quiescent(context.Context, Probe) (Quiescence, error) {
	return Quiescence{State: Quiescent, Reason: "its own removal takes it back"}, nil
}

// abandoningInstallation offers abandonment of the installation step on its
// Machine, as the provided-Machine enrollment does.
type abandoningInstallation struct{ coveringMachine }

func (a abandoningInstallation) Loci(block reconciliation.Block) []Locus {
	return append(a.coveringMachine.Loci(block), machineLocus(block, block.ID == "installation", Abandon)...)
}

func (a abandoningInstallation) Relax(ctx context.Context, block reconciliation.Block, method, machine string) (Removal, error) {
	if method != Abandon {
		return a.coveringMachine.Relax(ctx, block, method, machine)
	}
	return Removal{Description: "leave " + block.ID + " in place", Impacts: []string{"abandon " + block.ID}, Effects: keptEffects("the installation, left in place")}, nil
}

// poweredMachine is the Machine binding of an installed Machine: bound in
// the managed family, it reads the Machine's power.
type poweredMachine struct{ abandoningInstallation }

func (poweredMachine) StartPowerSecrets(reconciliation.Block) ([]string, error) { return nil, nil }

func (poweredMachine) StartPower(context.Context, Probe) (Quiescence, error) {
	return Quiescence{State: Quiescent, Reason: "it is stopped"}, nil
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
	h.reconfigure(func(cfg *TestConfig) { cfg.Capabilities = coverageResolver(c, covers, needs) })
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
	if _, err := destroyRelaxed(h, map[string]string{"rhel-01": EraseRetain}); err != nil {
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

// An abandonment of an installed Machine refuses before registration when
// the Machine holds a declared erase (OD36: never abandoned with its data
// left), naming the erase step and the context deletion; and, with no erase,
// while a step that cannot be abandoned still reaches that Machine: one its
// host's release retires, or one that runs its own removal there because its
// host's coverage misses its need. The destroy the remedy names is admitted.
func TestAnAbandonmentOfAHostARetainedStepStillNeedsRefuses(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		coverage, need string
		step, exit     string
	}{
		"a released host over a data-only erase":   {reconciliation.CoverageDataDisks, reconciliation.NeedHostReleased, "the step machine erases", "--purge --allow-orphans"},
		"an online removal over a data-only erase": {reconciliation.CoverageDataDisks, reconciliation.NeedRootGone, "the step machine erases", "--purge --allow-orphans"},
		"a released host with no erase":            {"", reconciliation.NeedHostReleased, "storage", "once Machine/rhel-01 can boot"},
		"an online removal with no erase":          {"", reconciliation.NeedRootGone, "storage", "once Machine/rhel-01 can boot"},
		"a released host over a root erase":        {reconciliation.CoverageRootErased, reconciliation.NeedHostReleased, "the step machine erases", "--purge --allow-orphans"},
		"a root step over a root erase":            {reconciliation.CoverageRootErased, reconciliation.NeedRootGone, "the step machine erases", "--purge --allow-orphans"},
	} {
		t.Run(name, func(t *testing.T) {
			h, _, _ := coverageHarness(t, test.coverage, test.need)
			completeApply(t, h)
			resolver := h.service.capabilities.(boundResolver)
			machine := CapabilityBinding{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}
			resolver[machine] = poweredMachine{resolver[machine].(abandoningInstallation)}
			h.reconfigure(func(c *TestConfig) {
				c.Capabilities = familyResolver{boundResolver: resolver, families: map[CapabilityBinding]string{machine: reconciliation.ManagedMachineFamily}}
			})
			abandon := map[string]string{"rhel-01": Abandon}
			_, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{Relaxations: abandon}})
			if firstCode(err) != "destroy.abandon-unsafe" {
				t.Fatalf("an unsafe abandonment = %v", diagnostics.Of(err))
			}
			if reported := diagnostics.Of(err)[0]; !strings.Contains(reported.Message, test.step) || !strings.Contains(reported.Remediation, "without --authorize abandon=rhel-01") || !strings.Contains(reported.Remediation, test.exit) {
				t.Fatalf("refusal = %+v, want the step and the exit named", reported)
			}
			if _, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy}); err != nil {
				t.Fatalf("the destroy the remedy names refused: %v", diagnostics.Of(err))
			}
		})
	}
}

// retainingStep is a step that releases its host only where its own request
// keeps the host's root, as a Ceph step whose root the API selects for erase.
type retainingStep struct {
	needingStep
	retains bool
}

func (s retainingStep) ReleasesRetainedRoots(reconciliation.Block) (bool, error) {
	return s.retains, nil
}

// A step whose release covers only roots it keeps needs its host's root gone
// where its request names a root for erase, so a data-only erase no longer
// retires it, while a root erase still does, and so does a waived one: the
// step takes its own state off the root the waiver keeps (B2066).
func TestAStepReleasingOnlyKeptRootsNeedsAnErasedRootGone(t *testing.T) {
	t.Parallel()
	applied, err := reconciliation.NewPlan(reconciliation.Apply, hostedDefinitions())
	if err != nil {
		t.Fatal(err)
	}
	for _, retains := range []bool{true, false} {
		for _, coverage := range []string{reconciliation.CoverageRootErased, reconciliation.CoverageDataDisks, reconciliation.CoverageWaived} {
			c := &retiringTestCapability{onlineTestCapability: &onlineTestCapability{testCapability: &testCapability{}}, hosts: map[string][]string{"storage": {"rhel-01"}}}
			covers, needs := coverage, reconciliation.NeedHostReleased
			resolver := coverageResolver(c, &covers, &needs)
			resolver[CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}] = retainingStep{needingStep{c, &needs}, retains}
			preview, err := RemovalPreview(context.Background(), resolver, applied, nil)
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			retires := retains || reconciliation.RootGone(coverage) || coverage == reconciliation.CoverageWaived
			if got := preview.LeavesWith["storage"]; retires != (len(got) != 0) {
				t.Fatalf("retains %t over %s leaves with %v, want retired %t", retains, coverage, got, retires)
			}
			if storage, _ := preview.Plan.Block("storage"); !retains && (storage.Inverse == nil || storage.Inverse.Needs != reconciliation.NeedRootGone) {
				t.Fatalf("a step erasing its root froze %+v, want needs root-gone", storage.Inverse)
			}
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

// A replacement of a removal that has no source lineage takes over a done
// step that leaves with a step that is not, as one with a lineage does.
func TestAReplacementWithoutASourceReopensADoneLeavingStep(t *testing.T) {
	t.Parallel()
	storage := stagedDefinition("storage", reconciliation.StageClusters)
	storage.Inverse = &reconciliation.Inverse{LeavesWith: []string{"machine"}}
	frozen, err := reconciliation.NewPlan(reconciliation.Destroy, []reconciliation.BlockDefinition{storage, onMachine(stagedDefinition("machine", reconciliation.StageMachines, "storage"), "rhel-01")})
	if err != nil {
		t.Fatal(err)
	}
	scope, err := replacementOf(context.Background(), nil, operationstore.Operation{}, frozen, map[string]reconciliation.BlockState{"storage": reconciliation.BlockDone, "machine": reconciliation.BlockFailed})
	if err != nil {
		t.Fatal(err)
	}
	if _, found := scope.owned.Block("storage"); !found || scope.started != 2 {
		t.Fatalf("the replacement takes over %v, want the done leaving step too", scope.owned.Blocks)
	}
}

func (c needingStep) Facts(block reconciliation.Block) (Facts, error) { return doubleFacts(c, block) }

func (m poweredMachine) Facts(block reconciliation.Block) (Facts, error) {
	return realizedFacts(m.abandoningInstallation.Facts(block))
}

// abandoningRealization also offers the abandonment of the Machine's own
// realizing step, as a lost virtual Machine's does.
type abandoningRealization struct{ poweredMachine }

func (a abandoningRealization) Loci(block reconciliation.Block) []Locus {
	return append(a.poweredMachine.Loci(block), machineLocus(block, block.ID == "machine", Abandon)...)
}

func (a abandoningRealization) Relax(ctx context.Context, block reconciliation.Block, method, machine string) (Removal, error) {
	if method == Abandon && block.ID == "machine" {
		return Removal{Description: "leave " + block.ID + " in place", Impacts: []string{"abandon " + block.ID}, Effects: keptEffects("the Machine, left in place")}, nil
	}
	return a.poweredMachine.Relax(ctx, block, method, machine)
}

// rootedStep places its storage on the root of the Machine it runs on.
type rootedStep struct{ needingStep }

func (s rootedStep) Removal(ctx context.Context, block reconciliation.Block) (Removal, error) {
	removal, err := s.needingStep.Removal(ctx, block)
	if block.ID == "storage" {
		removal.Effects = append(removal.Effects, reconciliation.LocatedEffect{Class: reconciliation.EffectData, Location: reconciliation.RootOf("rhel-01"), Object: "the storage data"})
	}
	return removal, err
}

// An abandoned realizing step deletes nothing, so an effect a step that
// retires with it left on its Machine is named retained by the abandonment,
// never leaving with a deletion that does not happen.
func TestNoEffectLeavesWithAnAbandonedRealization(t *testing.T) {
	t.Parallel()
	applied, err := reconciliation.NewPlan(reconciliation.Apply, hostedDefinitions())
	if err != nil {
		t.Fatal(err)
	}
	for _, need := range []string{reconciliation.NeedHostReleased, reconciliation.NeedRootGone} {
		c := &retiringTestCapability{onlineTestCapability: &onlineTestCapability{testCapability: &testCapability{}}, hosts: map[string][]string{"storage": {"rhel-01"}}}
		covers, needs := reconciliation.CoverageDeleted, need
		resolver := coverageResolver(c, &covers, &needs)
		machine := CapabilityBinding{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}
		resolver[machine] = abandoningRealization{poweredMachine{resolver[machine].(abandoningInstallation)}}
		resolver[CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}] = rootedStep{needingStep{c, &needs}}
		families := familyResolver{boundResolver: resolver, families: map[CapabilityBinding]string{machine: reconciliation.ManagedMachineFamily}}
		preview, err := RemovalPreview(context.Background(), families, applied, map[string]string{"rhel-01": Abandon})
		if err != nil {
			t.Fatalf("%s: %v", need, diagnostics.Of(err))
		}
		storage, _ := preview.Plan.Block("storage")
		stated := false
		for _, effect := range storage.Inverse.Effects {
			if effect.Object != "the storage data" {
				continue
			}
			stated = true
			if effect.Disposition.Kind != reconciliation.DispositionRetained || effect.Disposition.Reason != reconciliation.RetainedAbandonment {
				t.Fatalf("%s: the storage data froze %s, want it retained by the abandonment", need, effect.Line())
			}
		}
		if !stated {
			t.Fatalf("%s: the storage step froze %+v", need, storage.Inverse.Effects)
		}
	}
}
