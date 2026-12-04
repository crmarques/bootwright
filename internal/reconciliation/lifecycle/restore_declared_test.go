package lifecycle

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestARestoreObservesADeclaredBlockBeforeItsRetry(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.unread = map[string]bool{"install": true}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("an unknown outcome completed")
	}
	interrupted, _ := currentRecord(t, h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown}, {Effect: reconciliation.EffectCompleted, Evidence: []byte(`{"read":"removal"}`)}}
	removed, err := destroy(h)
	if err != nil || removed == nil || removed.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("destroy = %+v, %+v", removed, diagnostics.Of(err))
	}
	declared, found, err := storeOf(h).LastResolution(context.Background(), interrupted.ID, "install", 1)
	if err != nil || !found || declared.Outcome != reconciliation.OutcomeFailed || declared.Effect != reconciliation.EffectUnknown || string(declared.Evidence) != `{"read":"removal"}` {
		t.Fatalf("the declared row = %+v, %t, %v", declared, found, err)
	}
	h.capability.mutex.Lock()
	h.capability.executions, h.capability.outcomes, h.capability.observations = nil, nil, nil
	h.capability.mutex.Unlock()
	restored, err := apply(h)
	if err != nil || restored == nil || restored.Receipt.State != string(reconciliation.OperationDone) ||
		restored.Receipt.Operation == interrupted.ID || restored.Receipt.Operation == removed.Receipt.Operation {
		t.Fatalf("the restoring apply = %+v, %+v", restored, diagnostics.Of(err))
	}
	h.capability.mutex.Lock()
	defer h.capability.mutex.Unlock()
	applied := 0
	for _, execution := range h.capability.executions {
		if execution.Block.ID != "install" {
			continue
		}
		applied++
		if len(execution.PreviousEvidence) != 0 {
			t.Fatalf("the restored attempt was handed %s", execution.PreviousEvidence)
		}
	}
	if applied == 0 {
		t.Fatal("the restoring apply never reached the block")
	}
}
