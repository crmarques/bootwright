package lifecycle

import (
	"context"
	"errors"
	"maps"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func executedBlocks(h *harness) []string {
	h.capability.mutex.Lock()
	defer h.capability.mutex.Unlock()
	var out []string
	for _, execution := range h.capability.executions {
		out = append(out, execution.Block.ID)
	}
	return out
}

func storeOf(h *harness) *operationstore.Store {
	return operationstore.New(h.workspace.area, h.workspace.logArea, time.Now)
}

func requireNoAdapterOutput(t *testing.T, h *harness, operation, block string) {
	t.Helper()
	for name := range h.workspace.logArea.files {
		if strings.HasPrefix(name, operation+"/blocks/"+block+"/") && strings.HasSuffix(name, ".output") {
			t.Fatalf("the declared step %s left adapter output %s", block, name)
		}
	}
}

// A removal step whose capability declares no action of its own is settled
// by the engine: it runs no adapter, lends nothing and records unchanged,
// completed and done with no evidence.
func TestADeclaredRemovalRunsNoAdapterAndLendsNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "bravo")
	h.capability.secrets = []string{"lab-bmc-credentials"}
	h.capability.noAction = map[string]bool{"bravo": true}
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	applied := len(executedBlocks(h))
	h.capability.mutex.Lock()
	h.capability.attemptLends = map[string]int{}
	h.capability.mutex.Unlock()
	result, err := destroy(h)
	if err != nil || result == nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("destroy = %+v, %+v", result, diagnostics.Of(err))
	}
	_, plan := currentRecord(t, h)
	if block, _ := plan.Block("bravo"); block.Inverse == nil || block.Inverse.Basis != reconciliation.BasisDeclared {
		t.Fatalf("the declared step froze %+v", block.Inverse)
	}
	if slices.Contains(h.capability.destroys, "bravo") || !slices.Contains(h.capability.destroys, "alpha") {
		t.Fatalf("removals = %v", h.capability.destroys)
	}
	if executed := executedBlocks(h)[applied:]; slices.Contains(executed, "bravo") {
		t.Fatalf("the declared step was handed an execution and its lend: %v", executed)
	}
	h.capability.mutex.Lock()
	lends := maps.Clone(h.capability.attemptLends)
	h.capability.mutex.Unlock()
	if lends["bravo"] != 0 || lends["alpha"] == 0 {
		t.Fatalf("attempt lends through the bound material = %v, want none for the declared step and some for alpha", lends)
	}
	index, err := storeOf(h).Index(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	requireNoAdapterOutput(t, h, index.Current, "bravo")
	attempt, err := storeOf(h).Attempt(context.Background(), index.Current, "bravo", 1)
	if err != nil || attempt.Outcome != reconciliation.OutcomeUnchanged || attempt.Effect != reconciliation.EffectCompleted || len(attempt.Evidence) != 0 && string(attempt.Evidence) != "null" {
		t.Fatalf("the declared attempt recorded %+v, %v", attempt, err)
	}
	if record, err := storeOf(h).Block(context.Background(), index.Current, "bravo"); err != nil || record.State != reconciliation.BlockDone {
		t.Fatalf("the declared step is %+v, %v", record, err)
	}
}

// A declared removal step cut short after its attempt started resolves done
// on the continuation with no read: it performs nothing, and the declaration
// is its proof.
func TestAnInterruptedDeclaredRemovalResolvesWithoutARead(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "bravo")
	h.capability.noAction = map[string]bool{"bravo": true}
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	interrupted := false
	h.workspace.area.landing = func(operation, target string, _ map[string][]byte) error {
		if operation == "replace" && !interrupted && strings.HasSuffix(target, "/blocks/bravo/attempt-000001.json") {
			interrupted = true
			return errors.New("the controller lost power")
		}
		return nil
	}
	if _, err := destroy(h); err == nil || !interrupted {
		t.Fatalf("interrupted declared removal = %v, fired = %t", err, interrupted)
	}
	h.workspace.area.landing = nil
	before := len(blockCalls(h, "bravo"))
	result, err := destroy(h)
	if err != nil || result == nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("continued declared removal = %+v, %v", result, err)
	}
	if calls := blockCalls(h, "bravo"); len(calls) != before {
		t.Fatalf("the declared step was read: %v", calls[before:])
	}
	index, err := storeOf(h).Index(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resolution, found, err := storeOf(h).LastResolution(context.Background(), index.Current, "bravo", 1)
	if err != nil || !found || resolution.Effect != reconciliation.EffectCompleted || resolution.Outcome != reconciliation.OutcomeUnchanged {
		t.Fatalf("the declared step resolved %+v, %t, %v", resolution, found, err)
	}
}

// A fresh destroy over an apply cut short in a step whose removal is declared
// reads the apply's own observation first (D123). One that proves completion
// resolves the block done and captures what it produced; any other records
// the block unknown and failed with the outcome failed, never asking a check
// the declared removal does not have, and the destroy goes on.
func TestAFreshDestroyOverAnInterruptedApplyOfADeclaredStepRecordsUnknownFailed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		observed Observation
		effect   reconciliation.EffectState
		outcome  reconciliation.Outcome
		state    reconciliation.BlockState
		captured bool
	}{
		{name: "unread", observed: Observation{Effect: reconciliation.EffectUnknown},
			effect: reconciliation.EffectUnknown, outcome: reconciliation.OutcomeFailed, state: reconciliation.BlockFailed},
		{name: "proved complete", observed: Observation{Effect: reconciliation.EffectCompleted, Produced: producedKubeconfig()},
			effect: reconciliation.EffectCompleted, outcome: reconciliation.OutcomeChanged, state: reconciliation.BlockDone, captured: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, "install")
			h.capability.noAction = map[string]bool{"install": true}
			h.capability.declare("install", "kubeconfig")
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			if _, err := apply(h); err == nil {
				t.Fatal("an unknown outcome completed")
			}
			applied, _ := currentRecord(t, h)
			h.capability.observations = []Observation{tc.observed}
			result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Authorizations: []string{reconciliation.AuthorizationDataLoss}})
			if err != nil || result == nil || result.Receipt.State != string(reconciliation.OperationDone) {
				t.Fatalf("destroy = %+v, %+v", result, diagnostics.Of(err))
			}
			if !slices.Contains(h.capability.calls, "observe:install") || slices.Contains(h.capability.calls, "observe-removal:install") {
				t.Fatalf("calls = %v", h.capability.calls)
			}
			if slices.Contains(h.capability.destroys, "install") {
				t.Fatalf("the declared removal ran its adapter: %v", h.capability.destroys)
			}
			resolution, found, err := storeOf(h).LastResolution(context.Background(), applied.ID, "install", 1)
			if err != nil || !found || resolution.Effect != tc.effect || resolution.Outcome != tc.outcome {
				t.Fatalf("the apply block resolved %+v, %t, %v", resolution, found, err)
			}
			record, err := storeOf(h).Block(context.Background(), applied.ID, "install")
			if err != nil || record.State != tc.state {
				t.Fatalf("the apply block is %+v, %v", record, err)
			}
			if produced := slices.Contains(h.binder.journal, "produce install"); produced != tc.captured {
				t.Fatalf("custody journal %v", h.binder.journal)
			}
			if state, rolled, err := storeOf(h).RollForward(context.Background(), applied.ID, "install"); err != nil || state != tc.state || rolled {
				t.Fatalf("the stored resolution rolls the apply block forward to %s, %t, %v", state, rolled, err)
			}
			source, err := readDeferredSource(context.Background(), storeOf(h), operationstore.Operation{Source: applied.ID, DeferredSourceProofs: []string{"install"}})
			if err != nil || source.states["install"] != tc.state {
				t.Fatalf("the deferred source reads the apply block %s, %v", source.states["install"], diagnostics.Of(err))
			}
		})
	}
}

func lendingAnAttempt() bool {
	frames := make([]uintptr, 64)
	stack := runtime.CallersFrames(frames[:runtime.Callers(2, frames)])
	lends, attempts := false, false
	for frame, more := stack.Next(); ; frame, more = stack.Next() {
		lends = lends || strings.HasSuffix(frame.Function, ".stepMaterial.lendBound")
		attempts = attempts || strings.HasSuffix(frame.Function, ".engine.attempt")
		if !more {
			return lends && attempts
		}
	}
}
