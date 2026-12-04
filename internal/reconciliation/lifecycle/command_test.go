package lifecycle

import (
	"context"
	"reflect"
	"slices"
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
	for _, tc := range []struct {
		name     string
		floor    string
		clusters []string
		methods  map[string]string
		harness  func(*testing.T) *harness
	}{
		{name: "full", methods: map[string]string{"rhel-01": "retain"}, harness: func(t *testing.T) *harness {
			return scheduled(t, 1, definition("provider"), dependent("worker-a", "provider"))
		}},
		{name: "staged", floor: "machines", clusters: []string{"b", "a"}, methods: map[string]string{"rhel-01": "retain"}, harness: func(t *testing.T) *harness {
			return twoClusters(t)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := tc.harness(t)
			completeApply(t, h)
			asked := func() command {
				floor, err := floorOfCommand(tc.floor, slices.Clone(tc.clusters), tc.methods)
				if err != nil {
					t.Fatal(err)
				}
				return command{keepGoing: true, concurrency: 2, floor: floor, relaxing: relaxingOf(relaxingDestroy, tc.methods, []string{"rhel-02"})}
			}
			fixed, before := asked(), asked()
			ctx := context.Background()
			if err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
				_, err := h.service.serving(fixed).decider(nil).decide(ctx, view, reconciliation.Destroy, reconciliation.Selection{})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(fixed, before) {
				t.Fatalf("the decision changed its command from %+v to %+v", before, fixed)
			}
		})
	}
}
