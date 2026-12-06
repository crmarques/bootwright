package lifecycle

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func encodedPlanBytes(t *testing.T, plan reconciliation.Plan) int {
	t.Helper()
	encoded, err := canonicaljson.Encode(plan, canonicaljson.Line)
	if err != nil {
		t.Fatal(err)
	}
	return len(encoded) - 1
}

func removalBytes(t *testing.T, h *harness, applied reconciliation.Plan) (int, int) {
	t.Helper()
	inverse, err := applied.Inverse()
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	removal, err := h.service.removalOf(context.Background(), applied, operationstore.Executable{}, removalInputs{})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return encodedPlanBytes(t, inverse), encodedPlanBytes(t, removal)
}

func refusedForItsRemoval(t *testing.T, err error, ran []string) {
	t.Helper()
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "records.plan-too-large" {
		t.Fatalf("the apply whose removal outgrows the plan limit reported %+v (%v), want one records.plan-too-large", reported, err)
	}
	if len(ran) != 0 {
		t.Fatalf("the refused apply ran %v", ran)
	}
}

func TestAnApplyWhoseRealRemovalOutgrowsThePlanLimitIsRefused(t *testing.T) {
	t.Parallel()
	probe := newHarness(t, "a", "b")
	if _, err := apply(probe); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	_, applied := headPlan(t, probe)
	bare, real := removalBytes(t, probe, applied)
	if real <= bare {
		t.Fatalf("the removal encodes in %d bytes and the bare inverse in %d: the test needs the removal larger", real, bare)
	}
	h := newHarness(t, "a", "b")
	h.reconfigure(func(c *TestConfig) { c.Options.PlanBytes = bare + 1 })
	_, err := apply(h)
	refusedForItsRemoval(t, err, h.capability.applies)
	claimed, err := lineageReader(h).Claimed(context.Background())
	if err != nil || len(claimed) != 0 {
		t.Fatalf("the refused apply left %v (%v)", claimed, err)
	}
}

func TestAnAdditiveApplyWhoseMergedRemovalOutgrowsThePlanLimitIsRefused(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	root := f.root(t)
	_, applied := headPlan(t, f.harness)
	_, real := removalBytes(t, f.harness, applied)
	ran := len(f.capability.applies)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	f.reconfigure(func(c *TestConfig) { c.Options.PlanBytes = real + 1 })
	_, err := apply(f.harness)
	refusedForItsRemoval(t, err, f.capability.applies[ran:])
	if head, _ := headPlan(t, f.harness); head.ID != root.ID {
		t.Fatalf("the refused additive apply registered %s over %s", head.ID, root.ID)
	}
}

func TestOneCommandPlansTheRemovalOfEachDistinctAdmittedPlanOnce(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t)
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	served := f.service.serving(command{})
	decide := func(round int, planned int) {
		t.Helper()
		decided, _, err := served.decideShared(context.Background(), testContextName, reconciliation.Apply, reconciliation.Selection{}, nil)
		if err != nil || decided.predecessor == "" {
			t.Fatalf("decision %d = %+v (%v), want the additive apply", round, decided, err)
		}
		if served.removals.planned != planned {
			t.Fatalf("after decision %d the command planned %d removals, want %d", round, served.removals.planned, planned)
		}
	}
	decide(1, 1)
	decide(2, 1)
	decide(3, 1)
	f.publish("rev-3", addonBinding("cluster", "nmstate", "metallb"))
	decide(4, 2)
	decide(5, 2)
	if f.service.serving(command{}).removals.planned != 0 {
		t.Fatal("another command starts with the removals this command planned")
	}
}

func TestARestoringApplyWhoseMergedRemovalOutgrowsThePlanLimitIsRefused(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	completeApply(t, h)
	_, applied := headPlan(t, h)
	_, real := removalBytes(t, h, applied)
	stagedDestroy(t, h, reconciliation.StageClusters)
	removal, _ := currentRecord(t, h)
	h.capability.applies = nil
	h.reconfigure(func(c *TestConfig) { c.Options.PlanBytes = real })
	_, err := apply(h)
	refusedForItsRemoval(t, err, h.capability.applies)
	if current, _ := currentRecord(t, h); current.ID != removal.ID {
		t.Fatalf("the refused restore registered %s over the removal %s", current.ID, removal.ID)
	}
}
