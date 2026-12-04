package lifecycle

import (
	"context"
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type countingRecords struct {
	OperationStore
	reads map[string]int
}

func (c countingRecords) Index(ctx context.Context) (operationstore.Index, error) {
	c.reads["index"]++
	return c.OperationStore.Index(ctx)
}

func (c countingRecords) ReadOperation(ctx context.Context, id string) (operationstore.Operation, error) {
	c.reads["operation "+id]++
	return c.OperationStore.ReadOperation(ctx, id)
}

func (c countingRecords) ReadPlan(ctx context.Context, id string) (reconciliation.Plan, error) {
	c.reads["plan "+id]++
	return c.OperationStore.ReadPlan(ctx, id)
}

func (c countingRecords) Block(ctx context.Context, id, block string) (operationstore.BlockRecord, error) {
	c.reads["block "+id+"/"+block]++
	return c.OperationStore.Block(ctx, id, block)
}

func (c countingRecords) BlockStates(ctx context.Context, id string, plan reconciliation.Plan) (reconciliation.BlockStates, error) {
	c.reads["blocks "+id]++
	return c.OperationStore.BlockStates(ctx, id, plan)
}

func countedDecision(t *testing.T, h *harness, verb reconciliation.Verb) (operationPlan, map[string]int) {
	t.Helper()
	return countedDecisionUnder(t, h, verb, command{})
}

func countedDecisionUnder(t *testing.T, h *harness, verb reconciliation.Verb, fixed command) (operationPlan, map[string]int) {
	t.Helper()
	ctx := context.Background()
	reads := map[string]int{}
	decision := h.service.serving(fixed).decider(nil)
	factory := decision.operations
	decision.operations = func(records, logs operationstore.Area) OperationStore {
		return countingRecords{OperationStore: factory(records, logs), reads: reads}
	}
	var decided operationPlan
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) (err error) {
		decided, err = decision.decide(ctx, view, verb, reconciliation.Selection{})
		return err
	})
	if err != nil {
		t.Fatalf("the %s decision: %+v", verb, diagnostics.Of(err))
	}
	return decided, reads
}

func TestADecisionReadsTheCurrentRecordsOnce(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("provider"), dependent("worker-a", "provider"))
	completeApply(t, h)
	for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
		_, reads := countedDecision(t, h, verb)
		current := currentOperation(t, h)
		for _, read := range []string{"index", "operation " + current, "plan " + current, "block " + current + "/provider", "block " + current + "/worker-a"} {
			if reads[read] != 1 {
				t.Errorf("the %s decision read %s %d times, want once: %v", verb, read, reads[read], reads)
			}
		}
	}
	t.Run("a staged destroy over an unfinished apply", func(t *testing.T) {
		t.Parallel()
		h := twoClusters(t)
		h.capability.outcomeFor = map[string]Result{"gitops-a": {Outcome: reconciliation.OutcomeFailed}}
		if _, err := apply(h); err == nil {
			t.Fatal("the apply completed over a failing step")
		}
		floor, err := floorOfCommand(string(reconciliation.StageClusters), []string{"a"}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		decided, reads := countedDecisionUnder(t, h, reconciliation.Destroy, command{floor: floor})
		if decided.stage == nil {
			t.Fatalf("the destroy decided %+v, want a staged removal", decided)
		}
		current := currentOperation(t, h)
		for _, read := range []string{"index", "operation " + current, "plan " + current, "block " + current + "/alpha", "block " + current + "/cluster-a", "block " + current + "/cluster-b", "block " + current + "/gitops-a"} {
			if reads[read] != 1 {
				t.Errorf("the staged decision read %s %d times, want once: %v", read, reads[read], reads)
			}
		}
	})
}

func TestReadStandingIsPure(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("provider"), dependent("worker-a", "provider"))
	completeApply(t, h)
	ctx := context.Background()
	asked := func() command {
		return command{keepGoing: true, relaxing: relaxingOf(relaxingDestroy, map[string]string{"rhel-01": "retain"}, []string{"rhel-02"}, nil)}
	}
	decision := h.service.serving(asked()).decider(nil)
	var first, second facts
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		store := decision.store(view)
		index, err := store.Index(ctx)
		if err != nil {
			return err
		}
		if first, err = decision.readStanding(ctx, view, store, reconciliation.Destroy, index.Current); err != nil {
			return err
		}
		second, err = decision.readStanding(ctx, view, store, reconciliation.Destroy, index.Current)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) || first.operation.ID == "" || len(first.states) != 2 {
		t.Fatalf("two reads of the same records differ:\nfirst  %+v\nsecond %+v", first, second)
	}
	if !reflect.DeepEqual(decision.command, asked()) {
		t.Fatalf("readStanding changed the command it decides under to %+v", decision.command)
	}
}
