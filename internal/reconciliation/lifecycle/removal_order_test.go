package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func invertedOf(ids ...string) *[]string {
	inverted := append([]string{}, ids...)
	return &inverted
}

func frozenSteps(plan reconciliation.Plan) map[string]frozenStep {
	steps := map[string]frozenStep{}
	for _, block := range plan.Blocks {
		step := frozenStep{dependencies: block.Dependencies}
		if block.Inverse != nil {
			step.phase, step.inverted = block.Inverse.Phase, block.Inverse.Inverted
		}
		steps[block.ID] = step
	}
	return steps
}

func sameStep(a, b frozenStep) bool {
	return a.phase == b.phase && slices.Equal(a.dependencies, b.dependencies) && (a.inverted == nil) == (b.inverted == nil) && (a.inverted == nil || slices.Equal(*a.inverted, *b.inverted))
}

func TestARemovalFreezesItsPhasesAndTheOrderTheRunFollows(t *testing.T) {
	t.Parallel()
	h, capability := preStopHarness(t, false)
	completeApply(t, h)
	applied, _ := durableOperation(t, h)
	preview, err := RemovalPreview(context.Background(), testResolver{capability: capability}, frozenPlan(t, h, applied.ID), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]frozenStep{
		"storage":      {dependencies: []string{"installation"}, inverted: invertedOf()},
		"installation": {phase: reconciliation.PhasePreStop, dependencies: []string{}, inverted: invertedOf("storage")},
		"machine":      {phase: reconciliation.PhaseDeferredStop, dependencies: []string{"installation", "storage"}, inverted: invertedOf("installation")},
		"host":         {dependencies: []string{"machine"}},
	}
	got := frozenSteps(preview.Plan)
	for id, step := range want {
		if !sameStep(got[id], step) {
			t.Errorf("the removal froze %s as %+v (inverted %v), want %+v (inverted %v)", id, got[id], got[id].inverted, step, step.inverted)
		}
	}
	graph := removalGraph(preview.Plan)
	for _, block := range graph.Blocks {
		if want := map[string][]string{"storage": {}, "installation": {"storage"}, "machine": {"installation"}, "host": {"machine"}}[block.ID]; !slices.Equal(block.Dependencies, want) {
			t.Errorf("the restored graph orders %s after %v, want %v", block.ID, block.Dependencies, want)
		}
	}
	if ids := planIDs(graph); !slices.Equal(ids, []string{"storage", "installation", "machine", "host"}) {
		t.Errorf("the restored graph is ordered %v", ids)
	}
}

func TestAContinuationWithAMovedPhaseRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		move  func(*onlineTestCapability, *harness)
		named string
	}{
		"a step this build no longer removes before the stop": {func(c *onlineTestCapability, _ *harness) { c.preStop = map[string]bool{} }, "installation"},
		"a step this build removes online":                    {func(c *onlineTestCapability, _ *harness) { c.online = map[string]bool{"storage": true} }, "storage"},
		"a step whose replay this build calls safe": {func(c *onlineTestCapability, h *harness) {
			h.reconfigure(func(cfg *TestConfig) {
				cfg.Capabilities = testResolver{capability: replaySafePhases{c}}
			})
		}, "storage"},
	} {
		t.Run(name, func(t *testing.T) {
			h, capability := preStopHarness(t, false)
			completeApply(t, h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			requireFired(t, func() error { _, err := destroy(h); return err }())
			registered, _ := durableOperation(t, h)
			if registered.Verb != reconciliation.Destroy {
				t.Fatalf("seeded operation = %+v", registered)
			}
			test.move(capability, h)
			calls := len(h.capability.calls)
			_, err := destroy(h)
			if firstCode(err) != "destroy.inverse-moved" || len(h.capability.calls) != calls {
				t.Fatalf("a moved phase = %v after calls %v (%v)", diagnostics.Of(err), h.capability.calls[calls:], err)
			}
			if reported := diagnostics.Of(err)[0]; !strings.Contains(reported.Message, test.named) || !strings.Contains(reported.Remediation, registered.ID) {
				t.Fatalf("refusal = %+v, want the step %s and the removal named", reported, test.named)
			}
			if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName}); firstCode(err) != "destroy.inverse-moved" {
				t.Fatalf("the preview of a moved phase = %v", diagnostics.Of(err))
			}
			if after, _ := durableOperation(t, h); after.ID != registered.ID || after.State != registered.State {
				t.Fatalf("the refusal changed the removal from %+v to %+v", registered, after)
			}
		})
	}
}

type replaySafePhases struct{ *onlineTestCapability }

func (c replaySafePhases) Removal(ctx context.Context, block reconciliation.Block) (Removal, error) {
	removal, err := c.onlineTestCapability.Removal(ctx, block)
	removal.ReplaySafe = block.ID == "storage"
	return removal, err
}

func TestABlockDeclaringOnlineAndPreStopRemovalIsRefusedAtFreeze(t *testing.T) {
	t.Parallel()
	h, capability := preStopHarness(t, false)
	completeApply(t, h)
	applied, _ := durableOperation(t, h)
	capability.online = map[string]bool{"installation": true}
	if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName}); firstCode(err) != "engine.request-defect" || !strings.Contains(diagnostics.Of(err)[0].Message, "installation") {
		t.Fatalf("the preview of a step in both phases = %v", diagnostics.Of(err))
	}
	calls := len(h.capability.calls)
	if _, err := destroy(h); firstCode(err) != "engine.request-defect" || len(h.capability.calls) != calls {
		t.Fatalf("a destroy of a step in both phases = %v after calls %v", diagnostics.Of(err), h.capability.calls[calls:])
	}
	if after, _ := durableOperation(t, h); after.ID != applied.ID {
		t.Fatalf("the refusal registered %+v", after)
	}
}

func TestARemovalOverARemovalRestoresTheInvertedEdges(t *testing.T) {
	t.Parallel()
	h, capability := preStopHarness(t, false)
	completeApply(t, h)
	applied, _ := durableOperation(t, h)
	resolver := testResolver{capability: capability}
	fromApply, err := RemovalPreview(context.Background(), resolver, frozenPlan(t, h, applied.ID), nil)
	if err != nil {
		t.Fatal(err)
	}
	fromRemoval, err := RemovalPreview(context.Background(), resolver, fromApply.Plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := fromApply.Plan.Digest()
	if got, _ := fromRemoval.Plan.Digest(); got != want {
		t.Fatalf("the removal over a removal froze %+v, want %+v", frozenSteps(fromRemoval.Plan), frozenSteps(fromApply.Plan))
	}
}
