package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

type offlineRetirement struct{ *testCapability }

func (c offlineRetirement) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, RetiresOffline: "test retirement", EntryPower: capability.EntryRunning, Outputs: c.testCapability.Contract().Outputs}
}

func TestAFreshDestroyReadsAnOfflineRetirementsApplyObservationFirst(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		observed []Observation
		effect   reconciliation.EffectState
		outcome  reconciliation.Outcome
		state    reconciliation.BlockState
		custody  []string
	}{
		{name: "an apply observation that proves completion", observed: []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`), Produced: producedKubeconfig()}},
			effect: reconciliation.EffectCompleted, outcome: reconciliation.OutcomeChanged, state: reconciliation.BlockDone, custody: []string{"produce install", "withdraw install/kubeconfig"}},
		{name: "an apply observation that proves nothing", observed: []Observation{{Effect: reconciliation.EffectUnknown}, {Effect: reconciliation.EffectCompleted}},
			effect: reconciliation.EffectUnknown, outcome: reconciliation.OutcomeFailed, state: reconciliation.BlockFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, "install")
			h.capability.unread = map[string]bool{"install": true}
			h.capability.declare("install", "kubeconfig")
			h.reconfigure(func(cfg *TestConfig) { cfg.Capabilities = testResolver{capability: offlineRetirement{h.capability}} })
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			if _, err := apply(h); err == nil {
				t.Fatal("an unknown outcome completed")
			}
			applied, _ := currentRecord(t, h)
			h.capability.observations = tc.observed
			result, err := destroy(h)
			if err != nil || result == nil || result.Receipt.State != string(reconciliation.OperationDone) {
				t.Fatalf("destroy = %+v, %+v", result, diagnostics.Of(err))
			}
			if index := slices.Index(h.capability.calls, "observe:install"); index < 0 || slices.Index(h.capability.calls, "observe-removal:install") >= 0 && slices.Index(h.capability.calls, "observe-removal:install") < index {
				t.Fatalf("the apply observation did not run first: %v", h.capability.calls)
			}
			resolution, found, err := storeOf(h).LastResolution(context.Background(), applied.ID, "install", 1)
			if err != nil || !found || resolution.Effect != tc.effect || resolution.Outcome != tc.outcome {
				t.Fatalf("the apply block resolved %+v, %t, %v", resolution, found, err)
			}
			if record, err := storeOf(h).Block(context.Background(), applied.ID, "install"); err != nil || record.State != tc.state {
				t.Fatalf("the apply block is %+v, %v", record, err)
			}
			if tc.custody != nil && !slices.Equal(h.binder.journal, tc.custody) {
				t.Fatalf("custody journal %v", h.binder.journal)
			}
		})
	}
}
