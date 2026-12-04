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
	if state, recorded, err := engine.resolveUnknown(context.Background(), invocation{}, block, 1, 1, removalReading{}, "", false); state != "" || recorded || err == nil {
		t.Fatalf("a resolution without its capability returned %q recorded=%t (%v)", state, recorded, err)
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
