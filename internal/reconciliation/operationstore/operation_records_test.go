package operationstore

import (
	"bytes"
	"context"
	"errors"
	"path"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func plantOperationRecords(t *testing.T, area *memoryArea, op Operation) operationBytes {
	t.Helper()
	data, err := encodeOperation(op)
	if err != nil {
		t.Fatal(err)
	}
	area.directories[op.ID] = true
	area.files[path.Join(op.ID, "operation.json")] = data.registration
	area.files[path.Join(op.ID, "status.json")] = data.status
	return data
}

func TestAnOperationStatusUpdateNeverRewritesRegistration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha")
	op := testOperation(t, plan)
	if err := registerFixture(store, ctx, op, plan); err != nil {
		t.Fatal(err)
	}
	current, err := store.ReadOperation(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	registration := bytes.Clone(area.files[store.operationPath(op.ID)])
	onlyStatus := store.operationStatusPath(op.ID)
	area.fail["replace "+store.operationPath(op.ID)] = errors.New("registration is write-once")
	current.Bindings = []string{"new-binding"}
	current.State = reconciliation.OperationDone
	if err := store.UpdateOperation(ctx, current); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(area.files[store.operationPath(op.ID)], registration) {
		t.Fatal("custody and state update rewrote the original registration")
	}
	originalStatus := bytes.Clone(area.files[onlyStatus])
	current.Revision = "foreign-revision"
	if err := store.UpdateOperation(ctx, current); err == nil || !bytes.Equal(area.files[onlyStatus], originalStatus) {
		t.Fatal("status accepted an update from a changed registration")
	}
}

func TestAnOperationStatusFromAnotherRegistrationRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, area := newStore(t)
	op := testOperation(t, testPlan(t, "alpha"))
	original := plantOperationRecords(t, area, op)
	op.Revision = "foreign-revision"
	foreign := plantOperationRecords(t, area, op)
	area.files[store.operationStatusPath(op.ID)] = original.status
	_, err := store.ReadOperation(ctx, op.ID)
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != RecordsDamaged.Code {
		t.Fatalf("a mismatched status did not refuse as damaged: %+v", reported)
	}
	if !bytes.Equal(area.files[store.operationPath(op.ID)], foreign.registration) {
		t.Fatal("reader rewrote the registration while testing its status")
	}
}
