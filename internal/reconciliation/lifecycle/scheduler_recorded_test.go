package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type blockRecordStore struct {
	OperationStore
	record operationstore.BlockRecord
	err    error
}

func (s blockRecordStore) Block(context.Context, string, string) (operationstore.BlockRecord, error) {
	return s.record, s.err
}

type logOpenRefusing struct{ OperationStore }

func (logOpenRefusing) OpenLog(context.Context, string) (*operationstore.Log, error) {
	return nil, errors.New("the resolution log cannot open")
}

func TestANothingRecordedAttemptOrResolutionReportsRecordedFalse(t *testing.T) {
	t.Parallel()
	block := reconciliation.Block{BlockDefinition: definition("alpha")}
	engine := NewForTest(TestConfig{Capabilities: testResolver{missing: true}}).serving(command{})
	if state, recorded, err := engine.attempt(context.Background(), invocation{}, block, nil, 1, 1, nil); state != "" || recorded || err == nil {
		t.Fatalf("an attempt without its capability returned %q recorded=%t (%v)", state, recorded, err)
	}
	if state, recorded, err := engine.attempt(context.Background(), invocation{effects: map[string]bool{}}, block, nil, 1, 1, nil); state != "" || recorded || err == nil {
		t.Fatalf("an attempt outside the reviewed effects returned %q recorded=%t (%v)", state, recorded, err)
	}
	if state, recorded, err := engine.declaredAttempt(context.Background(), invocation{}, block, "", 1, 1); state != "" || recorded || err == nil {
		t.Fatalf("a declared attempt naming no basis returned %q recorded=%t (%v)", state, recorded, err)
	}
	if state, recorded, err := engine.resolveUnknown(context.Background(), invocation{}, block, 1, 1, removalReading{}, "", false); state != "" || recorded || err == nil {
		t.Fatalf("a resolution without its capability returned %q recorded=%t (%v)", state, recorded, err)
	}
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("alpha")})
	h.capability.outcomeFor = map[string]Result{"alpha": {Outcome: reconciliation.OutcomeUnknown, Evidence: attemptReceipt}}
	if err := applyOnce(h); err == nil {
		t.Fatal("an apply whose attempt was lost completed")
	}
	operation, _ := durableOperation(t, h)
	plan, err := recordsOf(h).ReadPlan(context.Background(), operation.ID)
	if err != nil || len(plan.Blocks) != 1 {
		t.Fatalf("the plan = %+v (%v)", plan, err)
	}
	var boundary *logBoundary
	err = h.workspace.MutateLifecycle(context.Background(), testContextName, func(tx Transaction) error {
		store := logOpenRefusing{h.service.options.Operations(tx.Operations(), tx.Logs())}
		boundary = newLogBoundary(store, operation.ID, nil)
		run := invocation{tx: tx, store: store, boundary: boundary, operation: operation, plan: plan}
		state, recorded, err := h.service.serving(command{}).resolveUnknown(context.Background(), run, plan.Blocks[0], 1, 1, removalReading{}, "", false)
		if state != "" || recorded || err != nil {
			t.Fatalf("a resolution whose log cannot open returned %q recorded=%t (%v)", state, recorded, err)
		}
		return nil
	})
	if err != nil || !boundary.faulted() {
		t.Fatalf("the log that could not open latched no fault (%v)", err)
	}
}

func TestDurableKeepsThePriorStateWhenNoRecordSaysOtherwise(t *testing.T) {
	t.Parallel()
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{definition("alpha")})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name               string
		record             operationstore.BlockRecord
		err                error
		recorded           bool
		durable, rereadsTo reconciliation.BlockState
	}{
		{"an empty record, nothing recorded", operationstore.BlockRecord{}, nil, false, reconciliation.BlockFailed, reconciliation.BlockFailed},
		{"an empty record, a state returned", operationstore.BlockRecord{}, nil, true, reconciliation.BlockFailed, reconciliation.BlockRunning},
		{"an unreadable record, nothing recorded", operationstore.BlockRecord{}, errors.New("unreadable"), false, reconciliation.BlockUnknown, reconciliation.BlockFailed},
		{"an unreadable record, a state returned", operationstore.BlockRecord{}, errors.New("unreadable"), true, reconciliation.BlockUnknown, reconciliation.BlockRunning},
		{"a record that reads done", operationstore.BlockRecord{State: reconciliation.BlockDone}, nil, true, reconciliation.BlockDone, reconciliation.BlockDone},
	}
	for _, tc := range cases {
		run := NewForTest(TestConfig{}).schedulerOver(nil, blockRecordStore{record: tc.record, err: tc.err}, approved{}, nil, operationstore.Operation{}, plan, nil, nil, reconciliation.Selection{})
		if got := run.durable(context.Background(), "alpha", reconciliation.BlockFailed); got != tc.durable {
			t.Errorf("%s: durable = %q, want %q", tc.name, got, tc.durable)
		}
		if got := run.reread(context.Background(), "alpha", reconciliation.BlockFailed, reconciliation.BlockRunning, tc.recorded); got != tc.rereadsTo {
			t.Errorf("%s: reread = %q, want %q", tc.name, got, tc.rereadsTo)
		}
	}
}
