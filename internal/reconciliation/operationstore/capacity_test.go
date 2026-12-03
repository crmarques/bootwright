package operationstore

import (
	"context"
	"strings"
	"testing"
)

// The counts CapacityUsage reports are the ones admission compares: a ledger
// one receipt below its limit has room and one at it has none, and a context
// retaining the operations an apply needs room for is admitted while one more
// retained directory refuses.
func TestCapacityUsageAgreesWithAdmission(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	request := ApplyInvocation{EntryPoint: "apply", Revision: operation.Revision}
	first, err := store.AdmitApplyInvocation(ctx, request, operation, plan, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Register(WithApplyInvocation(ctx, first), operation, plan); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishApplyInvocation(ctx, first, InvocationFailed); err != nil {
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
	if used.InvocationReceipts != 1 || used.InvocationBytes != len(area.files[ApplyInvocationRecordPath]) ||
		used.Operations != 1 || used.Entries != entries || used.Bytes != size {
		t.Fatalf("usage after one registered apply = %+v, the area holds %d entries and %d bytes", used, entries, size)
	}
	receipts, _ := store.ApplyInvocations(ctx)
	padded := func(count int) {
		history := invocationHistory{Version: 1}
		for sequence := 1; sequence <= count; sequence++ {
			receipt := receipts[0]
			receipt.Sequence = sequence
			history.Receipts = append(history.Receipts, receipt)
		}
		data, err := encode(history, MaxInvocationHistoryBytes)
		if err != nil {
			t.Fatal(err)
		}
		area.files[ApplyInvocationRecordPath] = data
	}
	for _, count := range []int{MaxApplyInvocations - 1, MaxApplyInvocations} {
		padded(count)
		used, err := store.CapacityUsage(ctx)
		if err != nil || used.InvocationReceipts != count || used.InvocationBytes != len(area.files[ApplyInvocationRecordPath]) {
			t.Fatalf("usage over %d receipts = %+v (%v)", count, used, err)
		}
		room, err := store.ApplyInvocationRoom(ctx, "")
		if err != nil || room != (used.InvocationReceipts < MaxApplyInvocations) {
			t.Fatalf("room over %d receipts = %t (%v) beside a limit of %d", count, room, err, MaxApplyInvocations)
		}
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
