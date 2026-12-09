package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type movingStatusStore struct {
	OperationStore
	reads *int
	moves int
}

func (s movingStatusStore) ReadOperation(ctx context.Context, id string) (operationstore.Operation, error) {
	operation, err := s.OperationStore.ReadOperation(ctx, id)
	if err == nil {
		operation.Updated = fmt.Sprintf("2026-01-01T00:00:%02dZ", min(*s.reads, s.moves))
	}
	return operation, err
}

func (s movingStatusStore) LogPaths(ctx context.Context, id string, plan reconciliation.Plan) ([]string, error) {
	(*s.reads)++
	return s.OperationStore.LogPaths(ctx, id, plan)
}

func TestStatusRechecksItsOperationBasis(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name  string
		moves int
		reads int
	}{
		{name: "stable", moves: 0, reads: 1},
		{name: "moves once", moves: 1, reads: 2},
		{name: "moves twice", moves: 2, reads: 2},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := newPlannedHarness(t, chainedDefinitions())
			completeApply(t, h)
			reads := 0
			store := h.service.options.Operations
			h.reconfigure(func(c *TestConfig) {
				c.Options.Operations = func(area, logs operationstore.Area) OperationStore {
					return movingStatusStore{OperationStore: store(area, logs), reads: &reads, moves: row.moves}
				}
			})
			status, err := h.service.Status(t.Context(), StatusRequest{ContextName: testContextName})
			if row.moves == 2 {
				refusedAs(t, err, statusBasisMoving)
				if status != nil {
					t.Fatal("status returned details from a moving record")
				}
			} else if err != nil || status == nil || status.Lifecycle == nil || len(status.Contradictions) != 0 {
				t.Fatalf("the settled status = %+v (%v)", status, err)
			}
			if reads != row.reads {
				t.Fatalf("status read %d snapshots, want %d", reads, row.reads)
			}
		})
	}
}

func TestStatusRechecksAfterReadingTheFrozenBinding(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h := newPlannedHarness(t, chainedDefinitions())
	completeApply(t, h)
	remover := h.service
	removed := false
	h.reconfigure(func(c *TestConfig) {
		c.Binder = &listedThen{testBinder: h.binder, then: func() {
			if _, err := remover.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
				t.Fatal(err)
			}
			removed = true
		}}
	})
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil || !removed || status == nil || status.Lifecycle == nil ||
		status.Lifecycle.Verb != "destroy" || len(status.Contradictions) != 0 {
		t.Fatalf("status kept the older snapshot after the destroy: %+v (%v)", status, err)
	}
}

type removedStatusOperation struct {
	OperationStore
	id      string
	blocked *bool
	before  func()
	cause   error
}

func (s removedStatusOperation) ReadOperation(ctx context.Context, id string) (operationstore.Operation, error) {
	if id == s.id && *s.blocked {
		if s.before != nil {
			*s.blocked = false
			s.before()
		}
		return operationstore.Operation{}, s.cause
	}
	return s.OperationStore.ReadOperation(ctx, id)
}

func TestStatusRetriesMissingRecordsOnlyWhenTheIndexMoves(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name      string
		moves     bool
		finalRead bool
	}{
		{name: "stable missing snapshot"},
		{name: "moves during snapshot", moves: true},
		{name: "stable missing recheck", finalRead: true},
		{name: "moves during recheck", moves: true, finalRead: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			ctx := t.Context()
			h := newPlannedHarness(t, chainedDefinitions())
			completeApply(t, h)
			old := currentOperation(t, h)
			dest := h.service
			var before func()
			if row.moves {
				before = func() {
					if _, err := dest.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
						t.Fatal(err)
					}
				}
			}
			store := h.service.options.Operations
			missing := errors.New("the indexed operation was not found")
			blocked := !row.finalRead
			h.reconfigure(func(c *TestConfig) {
				if row.finalRead {
					c.Binder = &listedThen{testBinder: h.binder, then: func() { blocked = true }}
				}
				c.Options.Operations = func(area, logs operationstore.Area) OperationStore {
					return removedStatusOperation{OperationStore: store(area, logs), id: old, blocked: &blocked, before: before, cause: missing}
				}
			})
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if !row.moves {
				if status != nil || !errors.Is(err, missing) {
					t.Fatalf("stable damage = %+v (%v)", status, err)
				}
				return
			}
			if err != nil || status == nil || status.Lifecycle == nil || status.Lifecycle.Verb != "destroy" {
				t.Fatalf("status did not recover after the index moved: %+v (%v)", status, err)
			}
		})
	}
}
