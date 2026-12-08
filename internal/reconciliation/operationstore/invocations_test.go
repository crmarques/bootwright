package operationstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestContinuationReceiptsHaveIndependentOutcomes(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	request := ApplyInvocation{EntryPoint: "apply", Revision: operation.Revision, Machines: []string{"alpha"}}
	first, err := store.AdmitApplyInvocation(ctx, request, operation, plan, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(WithApplyInvocation(ctx, first), operation, plan); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishApplyInvocation(ctx, first, InvocationUnknown); err != nil {
		t.Fatal(err)
	}
	for i, outcome := range []InvocationOutcome{InvocationCanceled, InvocationSucceeded} {
		sequence, err := store.AdmitApplyInvocation(ctx, request, operation, plan, false)
		if err != nil || sequence != i+2 {
			t.Fatalf("admitting receipt %d: %d (%v)", i+2, sequence, err)
		}
		data := slices.Clone(area.files[ApplyInvocationRecordPath])
		continued := request
		continued.Sequence = sequence
		changed := continued
		changed.Revision = "rev-" + strings.Repeat("cd", 32)
		if _, err := store.AdmitApplyInvocation(ctx, changed, operation, plan, false); invocationCode(err) != "operations.record-invalid" {
			t.Fatalf("the existing receipt admitted a different revision: %v", err)
		}
		changed = continued
		changed.Sequence = sequence + 1
		if _, err := store.AdmitApplyInvocation(ctx, changed, operation, plan, false); invocationCode(err) != "operations.record-invalid" {
			t.Fatalf("the store admitted work under an unknown sequence: %v", err)
		}
		if err := store.FinishApplyInvocation(ctx, sequence, InvocationOpen); err == nil {
			t.Fatal("an open outcome closed the receipt")
		}
		if _, err := store.AdmitApplyInvocation(ctx, continued, operation, plan, false); err != nil ||
			!bytes.Equal(data, area.files[ApplyInvocationRecordPath]) {
			t.Fatalf("re-proving the same phase changed its receipt: %v", err)
		}
		if err := store.FinishApplyInvocation(ctx, sequence, outcome); err != nil {
			t.Fatal(err)
		}
		if len(area.files[ApplyInvocationRecordPath]) != len(data) {
			t.Fatal("closing the receipt changed the space it uses")
		}
		if err := store.FinishApplyInvocation(ctx, sequence, InvocationPaused); err == nil {
			t.Fatal("a different outcome rewrote the closed receipt")
		}
	}
	receipts, err := store.ApplyInvocations(ctx)
	if err != nil || len(receipts) != 3 || receipts[1].Outcome.String() != "canceled" ||
		receipts[2].Outcome.String() != "succeeded" || !slices.Equal(receipts[1].Continued, []string{operation.ID}) {
		t.Fatalf("receipts = %+v (%v)", receipts, err)
	}
}

func TestInvocationAdmissionPreservesRemovalCapacityAndRejectsLostHistory(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	request := ApplyInvocation{EntryPoint: "apply", Revision: operation.Revision}
	sequence, err := store.AdmitApplyInvocation(ctx, request, operation, plan, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(WithApplyInvocation(ctx, sequence), operation, plan); err != nil {
		t.Fatal(err)
	}
	data := slices.Clone(area.files[ApplyInvocationRecordPath])
	delete(area.files, ApplyInvocationRecordPath)
	if _, err := store.AdmitApplyInvocation(ctx, request, operation, plan, false); invocationCode(err) != "operations.record-invalid" {
		t.Fatalf("apply over a lost ledger = %v", err)
	}
	area.files[ApplyInvocationRecordPath] = data
	area.files["retained.bin"] = make([]byte, MaxBytes-len(data))
	if _, err := store.AdmitApplyInvocation(ctx, request, operation, plan, false); !AtTheBound(err) ||
		!bytes.Equal(data, area.files[ApplyInvocationRecordPath]) {
		t.Fatalf("receipt over the removal reserve = %v", err)
	}
	delete(area.files, "retained.bin")
	receipts, _ := store.ApplyInvocations(ctx)
	full := invocationHistory{Version: InvocationLedgerVersion}
	for sequence := 1; sequence <= MaxApplyInvocations; sequence++ {
		receipt := receipts[0]
		receipt.Sequence = sequence
		full.Receipts = append(full.Receipts, receipt)
	}
	area.files[ApplyInvocationRecordPath], err = encode(full, MaxInvocationHistoryBytes)
	if err != nil {
		t.Fatal(err)
	}
	full.Receipts[0].Outcome = InvocationFailed
	area.files[ApplyInvocationRecordPath], err = encode(full, MaxInvocationHistoryBytes)
	if err != nil {
		t.Fatal(err)
	}
	if sequence, err := store.AdmitApplyInvocation(ctx, request, operation, plan, false); err != nil || sequence != MaxApplyInvocations+1 {
		t.Fatalf("a continuation at the ledger limit = %d (%v)", sequence, err)
	}
	if receipts, err := store.ApplyInvocations(ctx); err != nil || len(receipts) != MaxApplyInvocations+1 {
		t.Fatalf("the ledger past the limit reads %d receipts (%v)", len(receipts), err)
	}
	full = invocationHistory{Version: InvocationLedgerVersion}
	for sequence := 1; sequence <= MaxInvocationReceipts; sequence++ {
		receipt := receipts[0]
		receipt.Sequence, receipt.Outcome = sequence, InvocationFailed
		full.Receipts = append(full.Receipts, receipt)
	}
	area.files[ApplyInvocationRecordPath], err = encode(full, MaxInvocationHistoryBytes)
	if err != nil {
		t.Fatal(err)
	}
	data = slices.Clone(area.files[ApplyInvocationRecordPath])
	for _, fresh := range []bool{true, false} {
		if _, err := store.AdmitApplyInvocation(ctx, request, operation, plan, fresh); invocationCode(err) != "operations.retention-full" ||
			!bytes.Equal(data, area.files[ApplyInvocationRecordPath]) {
			t.Fatalf("a receipt over the hard ceiling (fresh %t) = %v", fresh, err)
		}
	}
	full.Receipts = append(full.Receipts, full.Receipts[0])
	full.Receipts[len(full.Receipts)-1].Sequence = MaxInvocationReceipts + 1
	if area.files[ApplyInvocationRecordPath], err = encode(full, 2*MaxInvocationHistoryBytes); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyInvocations(ctx); invocationCode(err) != "operations.record-invalid" {
		t.Fatalf("a ledger past the hard ceiling = %v", err)
	}
}

// The count of 256 refuses each call that would register new work, but never
// the continuation of the registered operation, which may go on to the hard
// ceiling.
func TestTheLedgerLimitRefusesNewWorkButNotAContinuation(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	request := ApplyInvocation{EntryPoint: "apply", Revision: operation.Revision}
	first, err := store.AdmitApplyInvocation(ctx, request, operation, plan, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(WithApplyInvocation(ctx, first), operation, plan); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishApplyInvocation(ctx, first, InvocationFailed); err != nil {
		t.Fatal(err)
	}
	for sequence := 2; sequence <= MaxApplyInvocations+3; sequence++ {
		admitted, err := store.AdmitApplyInvocation(ctx, request, operation, plan, false)
		if err != nil || admitted != sequence {
			t.Fatalf("continuation %d = %d (%v)", sequence, admitted, err)
		}
		if err := store.FinishApplyInvocation(ctx, admitted, InvocationFailed); err != nil {
			t.Fatal(err)
		}
	}
	data := slices.Clone(area.files[ApplyInvocationRecordPath])
	if _, err := store.AdmitApplyInvocation(ctx, request, operation, plan, true); invocationCode(err) != "operations.retention-full" ||
		!bytes.Equal(data, area.files[ApplyInvocationRecordPath]) {
		t.Fatalf("new work past the ledger limit = %v", err)
	}
}

func TestApplyInvocationRoomTellsTheLedgerLimitBeforeAdmissionDoes(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	request := ApplyInvocation{EntryPoint: "apply", Revision: operation.Revision}
	if room, err := store.ApplyInvocationRoom(ctx, ""); err != nil || !room {
		t.Fatalf("room over no ledger = %t (%v)", room, err)
	}
	first, err := store.AdmitApplyInvocation(ctx, request, operation, plan, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(WithApplyInvocation(ctx, first), operation, plan); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishApplyInvocation(ctx, first, InvocationFailed); err != nil {
		t.Fatal(err)
	}
	receipts, _ := store.ApplyInvocations(ctx)
	padded := func(count int, edit func(*ApplyInvocation)) {
		history := invocationHistory{Version: InvocationLedgerVersion}
		for sequence := 1; sequence <= count; sequence++ {
			receipt := receipts[0]
			receipt.Sequence = sequence
			if edit != nil {
				edit(&receipt)
			}
			history.Receipts = append(history.Receipts, receipt)
		}
		data, err := encode(history, MaxInvocationHistoryBytes)
		if err != nil {
			t.Fatal(err)
		}
		area.files[ApplyInvocationRecordPath] = data
	}
	padded(MaxApplyInvocations-1, nil)
	if room, err := store.ApplyInvocationRoom(ctx, ""); err != nil || !room {
		t.Fatalf("room at one receipt below the limit = %t (%v)", room, err)
	}
	padded(MaxApplyInvocations, nil)
	room, err := store.ApplyInvocationRoom(ctx, "")
	if err != nil || room {
		t.Fatalf("room at the receipt limit = %t (%v)", room, err)
	}
	_, refused := store.AdmitApplyInvocation(ctx, request, operation, plan, true)
	if !AtTheLedger(refused) || AtTheBound(refused) || invocationCode(refused) != "operations.retention-full" {
		t.Fatalf("admission at the receipt limit = %v", refused)
	}
	if room, err := store.ApplyInvocationRoom(ctx, operation.ID); err != nil || !room {
		t.Fatalf("room for a continuation at the receipt limit = %t (%v)", room, err)
	}
	if admitted, err := store.AdmitApplyInvocation(ctx, request, operation, plan, false); err != nil || admitted != MaxApplyInvocations+1 {
		t.Fatalf("a continuation at the receipt limit = %d (%v)", admitted, err)
	}
	padded(MaxInvocationReceipts, nil)
	if room, err := store.ApplyInvocationRoom(ctx, operation.ID); err != nil || room {
		t.Fatalf("room for a continuation at the hard ceiling = %t (%v)", room, err)
	}
	if _, refused := store.AdmitApplyInvocation(ctx, request, operation, plan, false); !AtTheLedger(refused) {
		t.Fatalf("a continuation at the hard ceiling = %v", refused)
	}
	names := func(count int) []string {
		machines := make([]string, count)
		for index := range machines {
			machines[index] = fmt.Sprintf("m%06d", index)
		}
		return machines
	}
	padded(1, func(receipt *ApplyInvocation) { receipt.Machines = names(1) })
	oneMachine := len(area.files[ApplyInvocationRecordPath])
	history, _, err := store.readInvocations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	probe := ApplyInvocation{EntryPoint: "apply", Revision: request.Revision, OwnershipID: operation.OwnershipID}
	if err := nextReceipt(&history, probe, receipts[0].Started, true); err != nil {
		t.Fatal(err)
	}
	twoReceipts, err := encodeLedger(history)
	if err != nil {
		t.Fatal(err)
	}
	// Leave enough space for the old probe, whose empty owner undercounted
	// the next receipt, but too little for the real receipt.
	target := MaxInvocationHistoryBytes - len(twoReceipts) + len(operation.OwnershipID)/2
	count := 1 + target/len(`"m000000",`)
	padded(1, func(receipt *ApplyInvocation) { receipt.Machines = names(count) })
	used := len(area.files[ApplyInvocationRecordPath])
	newReceiptBytes := len(twoReceipts) - oneMachine
	if used+newReceiptBytes <= MaxInvocationHistoryBytes || used+newReceiptBytes-len(operation.OwnershipID) > MaxInvocationHistoryBytes {
		t.Fatalf("fixture did not leave the exact owner accounting margin: used %d, next %d", used, newReceiptBytes)
	}
	if room, err := store.ApplyInvocationRoom(ctx, ""); err != nil || room {
		t.Fatalf("room beside a ledger of %d bytes = %t (%v)", len(area.files[ApplyInvocationRecordPath]), room, err)
	}
	_, refused = store.AdmitApplyInvocation(ctx, request, operation, plan, true)
	if !AtTheLedger(refused) {
		t.Fatalf("admission beside a ledger of %d bytes = %v", len(area.files[ApplyInvocationRecordPath]), refused)
	}
}

func TestInvocationHistoryRefusesMalformedReceipts(t *testing.T) {
	ctx := context.Background()
	valid := ApplyInvocation{
		Sequence: 1, Revision: "rev-" + strings.Repeat("ab", 32), EntryPoint: "prepare",
		Preparation: &reconciliation.PreparationScope{Command: "machine discover", Kind: "inventory", Targets: []string{"node"}},
		Started:     "2026-11-29T00:00:00Z", Recorded: "2026-11-29T00:00:00Z",
	}
	for _, test := range []struct {
		name string
		edit func(*invocationHistory)
	}{
		{"version", func(h *invocationHistory) { h.Version = 2 }},
		{"sequence", func(h *invocationHistory) { h.Receipts[0].Sequence++ }},
		{"timestamp", func(h *invocationHistory) { h.Receipts[0].Started, h.Receipts[0].Recorded = "x", "x" }},
		{"until", func(h *invocationHistory) { h.Receipts[0].Until = "invalid" }},
		{"scope", func(h *invocationHistory) { h.Receipts[0].Machines = []string{"z", "a"} }},
		{"purpose", func(h *invocationHistory) { h.Receipts[0].Preparation = nil }},
		{"targets", func(h *invocationHistory) { h.Receipts[0].Preparation = &reconciliation.PreparationScope{} }},
		{"duplicate-continuation", func(h *invocationHistory) {
			h.Receipts[0].Continued = []string{"op-abababababababababababababababab", "op-abababababababababababababababab"}
		}},
		{"too-many-continuations", func(h *invocationHistory) { h.Receipts[0].Continued = []string{"a", "b", "c"} }},
		{"renewals-over-budget", func(h *invocationHistory) { h.Receipts[0].Renewals = MaxProofRenewals + 1 }},
		{"negative-renewals", func(h *invocationHistory) { h.Receipts[0].Renewals = -1 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, area := newStore(t)
			history := invocationHistory{Version: InvocationLedgerVersion, Receipts: []ApplyInvocation{valid}}
			test.edit(&history)
			data, err := encode(history, MaxInvocationHistoryBytes)
			if err != nil {
				t.Fatal(err)
			}
			area.files[ApplyInvocationRecordPath] = data
			if receipts, err := store.ApplyInvocations(ctx); err == nil || len(receipts) != 0 {
				t.Fatalf("read a malformed receipt: %+v (%v)", receipts, err)
			}
		})
	}
	store, area := newStore(t)
	area.files[ApplyInvocationRecordPath] = []byte("{")
	if receipts, err := store.ApplyInvocations(ctx); err == nil || len(receipts) != 0 {
		t.Fatalf("read a torn ledger: %+v (%v)", receipts, err)
	}
}

func TestInvocationPublicationErrorsKeepPreviousBytes(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	request := ApplyInvocation{EntryPoint: "apply", Revision: operation.Revision}
	fault := errors.New("receipt publication failed")
	point := "replace " + ApplyInvocationRecordPath
	area.fail[point] = fault
	if sequence, err := store.AdmitApplyInvocation(ctx, request, operation, plan, true); sequence != 0 ||
		!errors.Is(err, fault) || area.files[ApplyInvocationRecordPath] != nil {
		t.Fatalf("admission after publication error = %d (%v)", sequence, err)
	}
	delete(area.fail, point)
	sequence, err := store.AdmitApplyInvocation(ctx, request, operation, plan, true)
	if err != nil {
		t.Fatal(err)
	}
	data := slices.Clone(area.files[ApplyInvocationRecordPath])
	area.fail[point] = fault
	if err := store.FinishApplyInvocation(ctx, sequence, InvocationSucceeded); !errors.Is(err, fault) ||
		!bytes.Equal(data, area.files[ApplyInvocationRecordPath]) {
		t.Fatalf("terminal publication after failure = %v", err)
	}
}

func invocationCode(err error) string {
	for _, entry := range diagnostics.Of(err) {
		return entry.Code
	}
	return ""
}

// A continuing apply invocation keeps the first passes of both removals, the
// one that takes the apply back and the one that replaces it: its receipt is
// refused one entry or one byte into the second removal's first pass, and
// admitted with that pass free.
func TestAContinuingInvocationKeepsTheRoomOfBothRemovals(t *testing.T) {
	ctx := context.Background()
	admitted := func(t *testing.T) (*Store, *memoryArea, Operation, reconciliation.Plan, ApplyInvocation, reservation) {
		store, area := newStore(t)
		plan := testPlan(t, "alpha", "beta")
		operation := testOperation(t, plan)
		request := ApplyInvocation{EntryPoint: "apply", Revision: operation.Revision}
		first, err := store.AdmitApplyInvocation(ctx, request, operation, plan, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Register(WithApplyInvocation(ctx, first), operation, plan); err != nil {
			t.Fatal(err)
		}
		if err := store.FinishApplyInvocation(ctx, first, InvocationFailed); err != nil {
			t.Fatal(err)
		}
		pass, err := store.firstRemoval(ctx, operation, plan)
		if err != nil {
			t.Fatal(err)
		}
		return store, area, operation, plan, request, pass
	}
	t.Run("entries", func(t *testing.T) {
		store, area, operation, plan, request, pass := admitted(t)
		area.files["filled/record-0"] = []byte("{}\n")
		held, _, err := store.area.Usage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		fillers := MaxEntries - RemovalOperations*pass.entries + 1 - held
		for index := 1; index <= fillers; index++ {
			area.files[fmt.Sprintf("filled/record-%d", index)] = []byte("{}\n")
		}
		data := slices.Clone(area.files[ApplyInvocationRecordPath])
		if _, err := store.AdmitApplyInvocation(ctx, request, operation, plan, false); !AtTheBound(err) ||
			!bytes.Equal(data, area.files[ApplyInvocationRecordPath]) {
			t.Fatalf("a receipt one entry into the replacing removal's first pass = %v", err)
		}
		delete(area.files, fmt.Sprintf("filled/record-%d", fillers))
		if _, err := store.AdmitApplyInvocation(ctx, request, operation, plan, false); err != nil {
			t.Fatalf("a receipt with both removals' first passes free = %+v", diagnostics.Of(err))
		}
	})
	t.Run("bytes", func(t *testing.T) {
		store, area, operation, plan, request, pass := admitted(t)
		_, size, err := store.area.Usage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		area.files["retained.bin"] = make([]byte, MaxBytes-RemovalOperations*pass.bytes+1-size)
		data := slices.Clone(area.files[ApplyInvocationRecordPath])
		if _, err := store.AdmitApplyInvocation(ctx, request, operation, plan, false); !AtTheBound(err) ||
			!bytes.Equal(data, area.files[ApplyInvocationRecordPath]) {
			t.Fatalf("a receipt one byte into the replacing removal's first pass = %v", err)
		}
	})
}
