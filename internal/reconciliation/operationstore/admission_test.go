package operationstore

import (
	"context"
	"fmt"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func registeredApply(t *testing.T, blocks ...string) (*Store, *memoryArea, Operation, reconciliation.Plan, reservation) {
	t.Helper()
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, blocks...)
	operation := testOperation(t, plan)
	if err := store.AdmitApplyCapacity(ctx, operation, plan, true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(WithInvocation(ctx, 1), operation, plan); err != nil {
		t.Fatal(err)
	}
	pass, err := store.firstRemoval(ctx, operation, plan)
	if err != nil {
		t.Fatal(err)
	}
	return store, area, operation, plan, pass
}

// A continuing apply keeps the first passes of both removals, the one that
// takes the apply back and the one that replaces it: it is refused one entry
// or one byte into the second removal's first pass, and admitted with that
// pass free. Admission writes nothing either way.
func TestAContinuingApplyKeepsTheRoomOfBothRemovals(t *testing.T) {
	ctx := context.Background()
	t.Run("entries", func(t *testing.T) {
		store, area, operation, plan, pass := registeredApply(t, "alpha", "beta")
		area.files["filled/record-0"] = []byte("{}\n")
		held, _, err := store.area.Usage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		fillers := MaxEntries - RemovalOperations*pass.entries + 1 - held
		for index := 1; index <= fillers; index++ {
			area.files[fmt.Sprintf("filled/record-%d", index)] = []byte("{}\n")
		}
		before := len(area.files)
		if err := store.AdmitApplyCapacity(ctx, operation, plan, false); !AtTheBound(err) || len(area.files) != before {
			t.Fatalf("a continuation one entry into the replacing removal's first pass = %v", err)
		}
		delete(area.files, fmt.Sprintf("filled/record-%d", fillers))
		if err := store.AdmitApplyCapacity(ctx, operation, plan, false); err != nil {
			t.Fatalf("a continuation with both removals' first passes free = %+v", diagnostics.Of(err))
		}
	})
	t.Run("bytes", func(t *testing.T) {
		store, area, operation, plan, pass := registeredApply(t, "alpha", "beta")
		_, size, err := store.area.Usage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		area.files["retained.bin"] = make([]byte, MaxBytes-RemovalOperations*pass.bytes+1-size)
		if err := store.AdmitApplyCapacity(ctx, operation, plan, false); !AtTheBound(err) {
			t.Fatalf("a continuation one byte into the replacing removal's first pass = %v", err)
		}
	})
}

// No count of earlier calls takes part in admission: thousands of
// continuations of one registered apply are each admitted, and a fresh apply
// is refused only by the retained-operation bound.
func TestApplyAdmissionNeverCountsEarlierCalls(t *testing.T) {
	ctx := context.Background()
	store, area, operation, plan, _ := registeredApply(t, "alpha")
	for call := range 5000 {
		if err := store.AdmitApplyCapacity(ctx, operation, plan, false); err != nil {
			t.Fatalf("continuation %d = %v", call+1, diagnostics.Of(err))
		}
	}
	if err := store.AdmitApplyCapacity(ctx, operation, plan, true); err != nil {
		t.Fatalf("a fresh apply after 5000 continuations = %v", diagnostics.Of(err))
	}
	for index := range MaxOperations {
		area.directories["slot-"+FormatIndex(index)] = true
	}
	if err := store.AdmitApplyCapacity(ctx, operation, plan, true); !AtTheBound(err) {
		t.Fatalf("a fresh apply beyond the retained-operation bound = %v", err)
	}
}
