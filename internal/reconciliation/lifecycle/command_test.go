package lifecycle

import (
	"context"
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func destroyDecisionUnder(t *testing.T, h *harness, fixed command) operationPlan {
	t.Helper()
	ctx := context.Background()
	var decided operationPlan
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) (err error) {
		decided, err = h.service.serving(fixed).decider(nil).decide(ctx, view, reconciliation.Destroy, reconciliation.Selection{})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return decided
}

func TestFrozenPhasesAreTheSameWithAndWithoutKeepGoing(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("provider"), dependent("worker-a", "provider"), dependent("worker-b", "provider"))
	completeApply(t, h)
	plain, keepGoing := destroyDecisionUnder(t, h, command{}), destroyDecisionUnder(t, h, command{keepGoing: true})
	if !plain.fresh || len(plain.plan.Blocks) == 0 {
		t.Fatalf("the destroy decided %+v, want a fresh removal", plain)
	}
	if !reflect.DeepEqual(plain.phases, keepGoing.phases) {
		t.Fatalf("the frozen phases differ under --keep-going:\nwithout %+v\nwith    %+v", plain.phases, keepGoing.phases)
	}
}

func TestADecisionLeavesTheCommandItServesAsItWas(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("provider"), dependent("worker-a", "provider"))
	completeApply(t, h)
	floor, err := floorOfCommand("", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	asked := func() command {
		return command{keepGoing: true, concurrency: 2, floor: floor, relaxing: relaxingOf(relaxingDestroy, map[string]string{"rhel-01": "retain"}, []string{"rhel-02"})}
	}
	fixed, before := asked(), asked()
	destroyDecisionUnder(t, h, fixed)
	if !reflect.DeepEqual(fixed, before) {
		t.Fatalf("the decision changed its command from %+v to %+v", before, fixed)
	}
}
