package lifecycle

import (
	"context"
	"errors"
	"path"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// cutCompletion arms the area so the completion of block's first attempt in
// whichever operation completes it next records its outcome and is then cut
// before its block record: the attempt record lands observed, and the block
// record's replacement fails without landing, or lands and then reports a
// failure when landsThenFails.
func cutCompletion(h *harness, block string, landsThenFails bool) *bool {
	cut := false
	h.workspace.area.landing = func(operation, target string, files map[string][]byte) error {
		if cut || operation != "replace" || !strings.HasSuffix(target, "/blocks/"+block+"/state.json") {
			return nil
		}
		if !strings.Contains(string(files[path.Join(path.Dir(target), "attempt-000001.json")]), `"phase":"observed"`) {
			return nil
		}
		cut = true
		if landsThenFails {
			h.workspace.area.failAfter["replace "+target] = errors.New("the record could not be read back")
			return nil
		}
		return errors.New("interrupted")
	}
	return &cut
}

// A completion cut between its attempt record and its block record already
// proved its outcome: the next invocation rolls the block forward to it and
// observes nothing live, then goes on as from that state.
func TestACompletionCutBeforeItsBlockRecordRollsForwardWithNoObservation(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	cut := cutCompletion(h, "bravo", false)
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("an apply whose completion was cut reported success")
	}
	h.workspace.area.landing = nil
	if !*cut {
		t.Fatal("no completion of bravo was cut")
	}
	if _, states := durableOperation(t, h); states["bravo"] != reconciliation.BlockRunning {
		t.Fatalf("the cut left %v, want bravo running", states)
	}
	if next := currentNextAction(t, h); next != "resolve" {
		t.Fatalf("the next action over a block that lost its executor is %q, want resolve", next)
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("the continuation = %v", err)
	}
	if len(h.capability.observes) != 0 {
		t.Fatalf("the continuation observed %v, want the completion rolled forward", h.capability.observes)
	}
	if record, states := durableOperation(t, h); record.State != reconciliation.OperationDone || states["bravo"] != reconciliation.BlockDone || states["charlie"] != reconciliation.BlockDone {
		t.Fatalf("the continuation left %s with %v", record.State, states)
	}
}

// A removal step whose failed completion landed and then reported a failure is
// recorded as it landed: the removal reads failed, not unknown, and the next
// destroy replaces it, as a failed removal is.
func TestAFailedRemovalWhoseCompletionReportedAFailureIsRecordedFailed(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	applyChained(t, h, nil)
	cut := cutCompletion(h, "bravo", true)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("a removal whose block failed reported success")
	}
	h.capability.outcomes, h.workspace.area.landing = nil, nil
	if !*cut {
		t.Fatal("no completion of bravo was cut")
	}
	record, states := durableOperation(t, h)
	if record.Verb != reconciliation.Destroy || record.State != reconciliation.OperationFailed || states["bravo"] != reconciliation.BlockFailed {
		t.Fatalf("the removal was recorded %s %s with %v, want a failed destroy", record.Verb, record.State, states)
	}
	if got := decisionOver(t, h, reconciliation.Destroy); got != "fresh destroy" {
		t.Fatalf("the next destroy decides %q, want a fresh destroy that replaces it", got)
	}
}

// A destroy killed after a step recorded failed and before it recorded its
// own state reads failed from its block records and is replaced as a failed
// removal is; one killed with another step still running reads failed too,
// and the replacement observes that step before it removes anything.
func TestACrashedRemovalReadsTheStateItsBlocksGive(t *testing.T) {
	t.Parallel()
	t.Run("failed only", func(t *testing.T) {
		t.Parallel()
		h := newPlannedHarness(t, chainedDefinitions())
		failedChainedRemoval(t, h)
		rewriteState(t, h, path.Join(currentOperation(t, h), "operation.json"), string(reconciliation.OperationRunning))
		if got := decisionOver(t, h, reconciliation.Destroy); got != "fresh destroy" {
			t.Fatalf("the destroy over a crashed failed removal decides %q, want a fresh destroy", got)
		}
		if next := currentNextAction(t, h); next != "destroy" {
			t.Fatalf("the next action is %q, want destroy", next)
		}
		status, err := h.service.Status(context.Background(), StatusRequest{ContextName: testContextName})
		if err != nil || status.Lifecycle == nil || status.Lifecycle.State != string(reconciliation.OperationFailed) {
			t.Fatalf("status = %+v (%v), want the removal read failed", status, err)
		}
	})
	t.Run("running beside failed resolves first", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "alpha", "bravo")
		completeApply(t, h)
		h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
		if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
			t.Fatal("a removal whose block failed reported success")
		}
		h.capability.outcomes = nil
		failed := failedBlockOf(t, h)
		other := "alpha"
		if failed == other {
			other = "bravo"
		}
		startRetry(t, h, currentOperation(t, h), other)
		rewriteState(t, h, path.Join(currentOperation(t, h), "operation.json"), string(reconciliation.OperationRunning))
		// A running step no live invocation holds is unproved as an unknown
		// one is, so the removal is continued, resolving that step first,
		// exactly as one holding a failed and an unknown step is.
		if got := decisionOver(t, h, reconciliation.Destroy); got != "continue" {
			t.Fatalf("the destroy over a crashed removal holding a running step decides %q, want its continuation", got)
		}
		removal := currentOperation(t, h)
		h.capability.destroys = nil
		_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
		if !strings.Contains(strings.Join(h.capability.observes, " "), other) {
			t.Fatalf("the continued removal observed %v (%v), want %s resolved first", h.capability.observes, diagnostics.Of(err), other)
		}
		if strings.HasPrefix(currentOperation(t, h), removal) == false {
			t.Fatalf("the destroy registered %s over the crashed removal %s, want it continued", currentOperation(t, h), removal)
		}
	})
}

// A resolution whose log could not be created leaves its record running, and
// status names that log fault as why the block is still unproved.
func TestAResolutionStoppedByItsLogNamesTheLogFault(t *testing.T) {
	t.Parallel()
	const block = "artifact-server-lab"
	h := newHarness(t, block)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unknown outcome reported success")
	}
	leaveExecutorDead(t, h, block)
	operation := currentOperation(t, h)
	h.workspace.logArea.fail["append "+path.Join(operation, "blocks", block, "attempt-000001-resolution-000001.jsonl")] = errors.New("no space")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); firstCode(err) != engineLogUnmaintained.Code {
		t.Fatalf("the continuation = %v, want %s", err, engineLogUnmaintained.Code)
	}
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil || status.Lifecycle == nil || len(status.Lifecycle.Blocks) != 1 {
		t.Fatalf("status = %+v (%v)", status, err)
	}
	unresolved := status.Lifecycle.Blocks[0].Unresolved
	if unresolved == nil || !strings.Contains(unresolved.Reason, "log fault") || unresolved.Remedy != engineLogUnmaintained.Remedy {
		t.Fatalf("status explains the block as %+v, want the log fault and its remedy", unresolved)
	}
}

// An attempt whose unknown outcome landed in its attempt record and was cut
// before its block record rolls forward only to unknown, which proves
// nothing: the next invocation observes that block itself, in the same
// invocation, rather than leaving it unproved.
func TestAnAttemptCutWhileRecordingUnknownIsObservedInTheNextInvocation(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeUnknown}}
	cut := cutCompletion(h, "bravo", false)
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("an apply whose completion was cut reported success")
	}
	h.workspace.area.landing, h.capability.outcomes = nil, nil
	if !*cut {
		t.Fatal("no completion of bravo was cut")
	}
	if _, states := durableOperation(t, h); states["bravo"] != reconciliation.BlockRunning {
		t.Fatalf("the cut left %v, want bravo running", states)
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: []byte(`{"ok":true}`)}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("the continuation = %v", err)
	}
	if !strings.Contains(strings.Join(h.capability.observes, " "), "bravo") {
		t.Fatalf("the continuation observed %v, want bravo observed in the same invocation", h.capability.observes)
	}
	if record, states := durableOperation(t, h); record.State != reconciliation.OperationDone || states["bravo"] != reconciliation.BlockDone {
		t.Fatalf("the continuation left %s with %v", record.State, states)
	}
}

// A resolution whose completion landed and then reported a failure holds the
// state its block record reads, not the unknown the failed write returned: the
// block it proved done admits its dependents in the same invocation.
func TestAResolutionWhoseCompletionReportedAFailureHoldsItsRecordedState(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("an apply whose block's outcome is unknown reported success")
	}
	h.capability.outcomes = nil
	cut := false
	h.workspace.area.landing = func(operation, target string, files map[string][]byte) error {
		if cut || operation != "replace" || !strings.HasSuffix(target, "/blocks/bravo/state.json") ||
			!strings.Contains(string(files[path.Join(path.Dir(target), "attempt-000001-resolution-000001.json")]), `"phase":"observed"`) {
			return nil
		}
		cut = true
		h.workspace.area.failAfter["replace "+target] = errors.New("the record could not be read back")
		return nil
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: []byte(`{"ok":true}`)}}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	h.workspace.area.landing = nil
	if !cut {
		t.Fatal("no resolution of bravo was cut")
	}
	if record, states := durableOperation(t, h); record.State != reconciliation.OperationDone || states["bravo"] != reconciliation.BlockDone || states["charlie"] != reconciliation.BlockDone {
		t.Fatalf("the apply left %s with %v (%v), want bravo's recorded done to admit charlie", record.State, states, err)
	}
}
