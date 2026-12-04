package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestARestoreRetriesADeclaredBlockInANewOperationWithNoEvidence(t *testing.T) {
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

func TestAnApplyObservesADeclaredBlockBeforeItsRetryInTheSameOperation(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		observed reconciliation.EffectState
		calls    []string
	}{
		"unperformed": {observed: reconciliation.EffectNoEffect, calls: []string{"observe:install", "apply:install"}},
		"completed":   {observed: reconciliation.EffectCompleted, calls: []string{"observe:install"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, "install")
			h.capability.unread = map[string]bool{"install": true}
			h.capability.outcomeFor = map[string]Result{"install": {Outcome: reconciliation.OutcomeUnknown}}
			if _, err := apply(h); err == nil {
				t.Fatal("an unknown outcome completed")
			}
			interrupted, _ := currentRecord(t, h)
			h.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown}, {Effect: reconciliation.EffectCompleted, Evidence: []byte(`{"read":"removal"}`)}}
			h.capability.quiescence = map[string]Quiescence{
				"install": {State: Live, Reason: "rhel-01 is running", Stop: "bootwright machine stop --name rhel-01"},
			}
			if _, err := destroy(h); firstCode(err) != "destroy.in-use" {
				t.Fatalf("destroy over a running machine = %+v", diagnostics.Of(err))
			}
			declared, found, err := storeOf(h).LastResolution(context.Background(), interrupted.ID, "install", 1)
			if err != nil || !found || !declared.Removal || declared.Outcome != reconciliation.OutcomeFailed || declared.Effect != reconciliation.EffectUnknown {
				t.Fatalf("the declared row = %+v, %t, %v", declared, found, err)
			}
			h.capability.mutex.Lock()
			h.capability.executions, h.capability.calls, h.capability.outcomeFor, h.capability.quiescence = nil, nil, nil, nil
			h.capability.observations = []Observation{{Effect: test.observed}}
			h.capability.mutex.Unlock()
			retried, err := apply(h)
			if err != nil || retried == nil || retried.Receipt.State != string(reconciliation.OperationDone) || retried.Receipt.Operation != interrupted.ID {
				t.Fatalf("the continuing apply = %+v, %+v", retried, diagnostics.Of(err))
			}
			h.capability.mutex.Lock()
			defer h.capability.mutex.Unlock()
			if !slices.Equal(h.capability.calls, test.calls) {
				t.Fatalf("calls = %v, want %v", h.capability.calls, test.calls)
			}
			for _, execution := range h.capability.executions {
				if len(execution.PreviousEvidence) != 0 {
					t.Fatalf("the retried block was handed %s", execution.PreviousEvidence)
				}
			}
		})
	}
}
