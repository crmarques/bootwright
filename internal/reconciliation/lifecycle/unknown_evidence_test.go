package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

var (
	attemptReceipt   = json.RawMessage(`{"receipt":"attempt"}`)
	refusedReading   = json.RawMessage(`{"receipt":"foreign"}`)
	completedReading = json.RawMessage(`{"receipt":"attempt","completed":true}`)
)

// unknownAfterRefusal leaves block alpha's apply unknown: its attempt records
// a receipt whose outcome was lost, and the resolution that follows reads
// evidence the capability refuses, which it records to explain the block.
func unknownAfterRefusal(t *testing.T) *harness {
	t.Helper()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("alpha")})
	h.capability.outcomeFor = map[string]Result{"alpha": {Outcome: reconciliation.OutcomeUnknown, Evidence: attemptReceipt}}
	if err := applyOnce(h); err == nil {
		t.Fatal("an apply whose attempt was lost completed")
	}
	h.capability.outcomeFor = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown, Evidence: refusedReading}}
	if err := applyOnce(h); err == nil {
		t.Fatal("an apply whose observation was refused completed")
	}
	operation, _ := durableOperation(t, h)
	resolution, found, err := recordsOf(h).LastResolution(context.Background(), operation.ID, "alpha", 1)
	if err != nil || !found || resolution.Effect != reconciliation.EffectUnknown || string(resolution.Evidence) != string(refusedReading) {
		t.Fatalf("the refused reading was not recorded to explain the block: %+v %v %v", resolution, found, err)
	}
	return h
}

func handedRefused(h *harness) []string {
	var handed []string
	for _, execution := range h.capability.executions {
		if strings.Contains(string(execution.PreviousEvidence), "foreign") {
			handed = append(handed, execution.Block.ID)
		}
	}
	return handed
}

// An unknown resolution's evidence explains its block and is never a later
// execution's PreviousEvidence: diff's observation, the apply that resolves
// the block again and the removal are each handed the last evidence of a
// known effect.
func TestAnUnknownResolutionsEvidenceIsNeverLaterPreviousEvidence(t *testing.T) {
	t.Parallel()
	h := unknownAfterRefusal(t)
	before := len(h.capability.executions)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown}}
	if _, err := h.service.Diff(context.Background(), DiffRequest{ContextName: testContextName, Observe: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: completedReading}}
	if err := applyOnce(h); err != nil {
		t.Fatal(err)
	}
	if _, err := destroy(h); err != nil {
		t.Fatal(err)
	}
	if handed := handedRefused(h); len(handed) != 0 {
		t.Fatalf("a refused reading reached later executions of %v", handed)
	}
	later := h.capability.executions[before:]
	if len(later) != 3 || string(later[0].PreviousEvidence) != string(attemptReceipt) || string(later[1].PreviousEvidence) != string(attemptReceipt) ||
		string(later[2].PreviousEvidence) != string(completedReading) {
		for _, execution := range later {
			t.Logf("%s handed %s", execution.Block.ID, execution.PreviousEvidence)
		}
		t.Fatal("diff, the resolving apply and the removal were not handed the last evidence of a known effect")
	}
}

// receiptPinning refuses before it runs when the receipt it is handed is not
// one it accepts, as the vSphere Machine does with a recorded VM receipt.
type receiptPinning struct{ *testCapability }

func (c receiptPinning) Observe(ctx context.Context, execution Execution) (Observation, error) {
	if strings.Contains(string(execution.PreviousEvidence), "foreign") {
		c.record(&c.calls, "refused:"+execution.Block.ID)
		return Observation{Effect: reconciliation.EffectUnknown}, errors.New("the VM receipt belongs to another operation")
	}
	return c.testCapability.Observe(ctx, execution)
}

// The vSphere poison: one refused reading recorded to explain the block must
// not make the next reading refuse before it runs: diff's reading of the
// healthy target reaches it.
func TestARefusedReadingDoesNotRefuseTheNextReading(t *testing.T) {
	t.Parallel()
	h := unknownAfterRefusal(t)
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: receiptPinning{h.capability}} })
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: completedReading}}
	if _, err := h.service.Diff(context.Background(), DiffRequest{ContextName: testContextName, Observe: true}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"apply:alpha", "observe:alpha", "observe:alpha"}; !slices.Equal(h.capability.calls, want) {
		t.Fatalf("the reading after a refused one made %v, want %v", h.capability.calls, want)
	}
}

// The probes and executions built from a block's settled record (start
// power, sign-on, admin credentials) are handed no evidence from a resolution
// that left the block unknown, and previous evidence falls back to the attempt
// it resolved.
func TestASettledUnknownResolutionHandsOnNoEvidence(t *testing.T) {
	t.Parallel()
	h := unknownAfterRefusal(t)
	operation, _ := durableOperation(t, h)
	settled, err := settledPreviousEvidence(context.Background(), recordsOf(h), operation.ID, "alpha")
	if err != nil || len(settled) != 0 {
		t.Fatalf("the unknown block's settled record handed on %s (%v)", settled, err)
	}
	previous, err := previousBlockEvidence(context.Background(), recordsOf(h), operation.ID, "alpha")
	if err != nil || string(previous) != string(attemptReceipt) {
		t.Fatalf("previous evidence = %s (%v), want the attempt's receipt", previous, err)
	}
}

// A resolution that read the effect is evidence a later execution is handed.
func TestPreviousEvidenceSkipsOnlyUnknownResolutions(t *testing.T) {
	t.Parallel()
	history := evidenceHistory{
		attempts:    []operationstore.Attempt{{Phase: "observed", Effect: reconciliation.EffectUnknown, Evidence: attemptReceipt}},
		resolutions: map[int]operationstore.Attempt{1: {Phase: "observed", Resolution: 1, Effect: reconciliation.EffectUnknown, Evidence: refusedReading}},
	}
	got, err := previousBlockEvidence(context.Background(), history, "operation", "block")
	if err != nil || string(got) != string(attemptReceipt) {
		t.Fatalf("an unknown resolution handed on %s (%v)", got, err)
	}
	history.resolutions[1] = operationstore.Attempt{Phase: "observed", Resolution: 1, Effect: reconciliation.EffectPartial, Evidence: completedReading}
	got, err = previousBlockEvidence(context.Background(), history, "operation", "block")
	if err != nil || string(got) != string(completedReading) {
		t.Fatalf("a partial resolution handed on %s (%v)", got, err)
	}
}

// cephShaped explains an unknown cluster from the evidence its resolution
// recorded, as the Ceph core capability names a foreign FSID.
type cephShaped struct{ *testCapability }

func (cephShaped) Unresolved(verb reconciliation.Verb, block reconciliation.Block, evidence json.RawMessage, _ []OwnedBlock) (Unresolved, bool) {
	if !strings.Contains(string(evidence), "foreign") {
		return Unresolved{}, false
	}
	return Unresolved{Cause: UnknownForeign, Subject: "CephCluster " + block.Object, Reason: "the cluster on Machine ceph-01 reports FSID 00000000-0000-4000-8000-00000000f0e1, not the one its " + string(verb) + " froze",
		Remedy: "restore the cluster this context created on Machine ceph-01"}, true
}

// Status shows the capability's reason for an unknown block, read from the
// evidence the refused reading recorded, which is kept to explain it.
func TestStatusShowsTheCapabilitysReasonFromTheRefusedReading(t *testing.T) {
	t.Parallel()
	h := unknownAfterRefusal(t)
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: cephShaped{h.capability}} })
	got := blockUnresolved(t, h, "alpha")
	if got.Cause != UnknownForeign || got.Subject != "CephCluster alpha" || !strings.Contains(got.Reason, "reports FSID 00000000-0000-4000-8000-00000000f0e1") ||
		got.Remedy != "restore the cluster this context created on Machine ceph-01" {
		t.Fatalf("status explained %+v", got)
	}
}
