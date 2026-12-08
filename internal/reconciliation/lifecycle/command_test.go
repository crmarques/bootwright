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
	h, _ := retiringHarness(t, []reconciliation.BlockDefinition{
		stagedDefinition("host", reconciliation.StageSubstrates),
		onMachine(stagedDefinition("machine", reconciliation.StageMachines, "host"), "rhel-01"),
		onMachine(stagedDefinition("machine-z", reconciliation.StageMachines, "host"), "rhel-02"),
		stagedDefinition("installation", reconciliation.StageClusters, "machine", "machine-z"),
		stagedDefinition("storage", reconciliation.StageClusters, "installation"),
	}, []string{"rhel-01", "rhel-02"})
	completeApply(t, h)
	plain, keepGoing := destroyDecisionUnder(t, h, command{}), destroyDecisionUnder(t, h, command{keepGoing: true})
	if !plain.fresh || len(plain.plan.Blocks) == 0 {
		t.Fatalf("the destroy decided %+v, want a fresh removal", plain)
	}
	if proofs := plain.phases.retirementProofs["storage"]; !plain.phases.retired["storage"] || len(proofs) != 2 {
		t.Fatalf("the storage retires with %v (retired %v), want one proof for each of its two hosts", proofs, plain.phases.retired)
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
				floor, err := floorOfCommand(tc.floor, slices.Clone(tc.clusters), nil, tc.methods, nil)
				if err != nil {
					t.Fatal(err)
				}
				return command{keepGoing: true, concurrency: 2, floor: floor, relaxing: relaxingOf(relaxingDestroy, tc.methods, []string{"rhel-02"}, nil)}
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

func TestAnApplyRefusesTheCommandFieldsOnlyADestroyTakes(t *testing.T) {
	t.Parallel()
	for name, asked := range map[string]Command{
		"floor":        {Floor: string(reconciliation.StageMachines)},
		"clusters":     {FloorClusters: []string{"a"}},
		"keep-going":   {KeepGoing: true},
		"relaxation":   {Relaxations: map[string]string{"rhel-01": "retain"}},
		"unregistered": {Unregistered: []string{"rhel-02"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := scheduled(t, 1, definition("provider"))
			before := untouchedOf(h)
			_, applied := h.service.Apply(t.Context(), ApplyRequest{ContextName: testContextName, Command: asked, SkipConfirmation: true})
			_, previewed := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Apply, Command: asked})
			if firstCode(applied) != engineInputInvalid.Code || firstCode(previewed) != engineInputInvalid.Code {
				t.Fatalf("an apply asked %+v returned %v, its preview %v; want %s", asked, applied, previewed, engineInputInvalid.Code)
			}
			before.require(t, h)
		})
	}
}
