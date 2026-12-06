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
