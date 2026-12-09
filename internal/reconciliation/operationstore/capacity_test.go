package operationstore

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// The counts CapacityUsage reports are the ones admission compares: a
// context retaining the operations an apply needs room for is admitted while
// one more retained directory refuses. No history count is reported, since
// the context journal never refuses a command.
func TestCapacityUsageAgreesWithAdmission(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	if err := store.AdmitApplyCapacity(ctx, operation, plan, true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(WithInvocation(ctx, 1), operation, plan); err != nil {
		t.Fatal(err)
	}
	used, err := store.CapacityUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entries, size, err := area.Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if used.Operations != 1 || used.Entries != entries || used.Bytes != size {
		t.Fatalf("usage after one registered apply = %+v, the area holds %d entries and %d bytes", used, entries, size)
	}
	other := "op-" + strings.Repeat("cd", 16)
	needed := AdmissionOperations(plan)
	for index := range MaxOperations - needed - 1 {
		area.directories["slot-"+FormatIndex(index)] = true
	}
	if used, err := store.CapacityUsage(ctx); err != nil || used.Operations != MaxOperations-needed {
		t.Fatalf("usage beside %d retained directories = %+v (%v)", MaxOperations-needed, used, err)
	}
	if err := store.Claim(ctx, other, plan); err != nil {
		t.Fatalf("a claim at %d retained operations, the most an apply needing %d fits beside, refused: %v", MaxOperations-needed, needed, err)
	}
	if used, err := store.CapacityUsage(ctx); err != nil || used.Operations != MaxOperations-needed+1 {
		t.Fatalf("usage beside the claim = %+v (%v)", used, err)
	}
	if err := store.Claim(ctx, "op-"+strings.Repeat("ef", 16), plan); !AtTheBound(err) {
		t.Fatalf("a claim beyond the retained-operation bound = %v", err)
	}
}

// RoomFor answers what a claim of the same verb would be told at each of the
// three bounds admission checks, at the last count that fits and one past it.
func TestRoomForAgreesWithAdmission(t *testing.T) {
	ctx := context.Background()
	apply, err := reconciliation.NewPlan(reconciliation.Apply, nil)
	if err != nil {
		t.Fatal(err)
	}
	removal, err := reconciliation.NewPlan(reconciliation.Destroy, nil)
	if err != nil {
		t.Fatal(err)
	}
	registration, err := ClaimRegistrationBytes(apply)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		name string
		plan reconciliation.Plan
		fill func(area *memoryArea, extra int)
	}{
		{"an apply and the operation directories", apply, func(area *memoryArea, extra int) {
			for index := range MaxOperations - AdmissionOperations(apply) + extra {
				area.directories["slot-"+FormatIndex(index)] = true
			}
		}},
		{"a removal and the operation directories", removal, func(area *memoryArea, extra int) {
			for index := range MaxOperations - AdmissionOperations(removal) + extra {
				area.directories["slot-"+FormatIndex(index)] = true
			}
		}},
		{"an apply and the area's bytes", apply, func(area *memoryArea, extra int) {
			area.files["filled/output"] = make([]byte, MaxBytes-AdmissionBytes(apply, 0)-int64(registration)+int64(extra))
		}},
		{"an apply and the area's entries", apply, func(area *memoryArea, extra int) {
			for index := range MaxEntries - AdmissionEntries(apply) - 1 + extra {
				area.files["filled/record-"+FormatIndex(index)] = nil
			}
		}},
	} {
		for extra, want := range map[int]bool{0: true, 1: false} {
			t.Run(row.name, func(t *testing.T) {
				store, area := newStore(t)
				row.fill(area, extra)
				room, err := store.RoomFor(ctx, row.plan.Verb)
				if err != nil || room != want {
					t.Fatalf("room with %d past the last fit = %t (%v), want %t", extra, room, err, want)
				}
				claimed := store.Claim(ctx, "op-"+strings.Repeat("cd", 16), row.plan)
				if (claimed == nil) != want {
					t.Fatalf("a claim with %d past the last fit = %v, want admitted %t", extra, claimed, want)
				}
			})
		}
	}
}
