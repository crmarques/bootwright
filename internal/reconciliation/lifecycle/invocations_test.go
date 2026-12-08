package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func TestInvocationHistoryAtApplyPublicationBoundaries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, test := range []struct {
		name, point          string
		receipts, operations int
	}{
		{"before-admission", "replace apply-invocations.json#1", 0, 0},
		{"before-registration", "replace index.json#1", 1, 0},
		{"after-effect", "replace apply-invocations.json#2", 1, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := newKillRig(t)
			points := &killPoints{key: test.point, counts: map[string]int{}}
			rig.arm(points)
			if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err == nil || points.snapshot == nil {
				t.Fatalf("apply did not stop at %s: %v (%v)", test.point, err, points.keys)
			}
			service := rig.over(points.snapshot)
			status, err := service.Status(ctx, StatusRequest{ContextName: testContextName, History: true})
			if err != nil {
				t.Fatal(err)
			}
			h := status.History
			if len(h.Invocations) != test.receipts || len(h.Operations) != test.operations {
				t.Fatalf("history = %+v", h)
			}
			if test.receipts != 0 && h.Invocations[0].Receipt.Outcome != operationstore.InvocationOpen {
				t.Fatalf("interrupted receipt = %+v", h.Invocations[0])
			}
			if test.operations != 0 && h.Operations[0].State != reconciliation.OperationDone {
				t.Fatalf("operation at terminal receipt publication = %+v", h.Operations[0])
			}
		})
	}
}

// An apply whose closing publication fails reports
// engine.invocation-outcome-unrecorded and leaves the receipt open, while the
// operation and block records keep their own outcomes.
func TestAnApplyThatCannotConfirmItsInvocationOutcomeReportsItUnrecorded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha")
	h.capability.hold = func(string) {
		h.workspace.area.mutex.Lock()
		defer h.workspace.area.mutex.Unlock()
		h.workspace.area.fail["replace "+operationstore.ApplyInvocationRecordPath] = errors.New("interrupted")
	}
	_, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if !slices.ContainsFunc(diagnostics.Of(err), func(d diagnostics.Diagnostic) bool {
		return d.Code == engineInvocationOutcomeUnrecorded.Code
	}) {
		t.Fatalf("the apply reported %+v (%v), want %s", diagnostics.Of(err), err, engineInvocationOutcomeUnrecorded.Code)
	}
	h.workspace.area.mutex.Lock()
	delete(h.workspace.area.fail, "replace "+operationstore.ApplyInvocationRecordPath)
	h.workspace.area.mutex.Unlock()
	if operation, _ := durableOperation(t, h); operation.State != reconciliation.OperationDone || blockState(t, h, "alpha") != reconciliation.BlockDone {
		t.Fatalf("the operation %+v and block %s lost their own outcomes", operation, blockState(t, h, "alpha"))
	}
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName, History: true})
	if err != nil || len(status.History.Invocations) != 1 || status.History.Invocations[0].Receipt.Outcome != operationstore.InvocationOpen {
		t.Fatalf("history = %+v (%v), want one open receipt", status.History, err)
	}
}

func TestApplyInvocationLimitsLeaveDestroyAvailable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDiffHarness(t, "alpha")
	keepHistory(f.harness, keptHistory{})
	id := f.apply(t)
	request := StatusRequest{ContextName: testContextName, History: true}
	status, err := f.service.Status(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	receipt := status.History.Invocations[0].Receipt
	retained := f.workspace.area.files[operationstore.ApplyInvocationRecordPath]
	var records []operationstore.ApplyInvocation
	for ordinal := 1; ordinal <= operationstore.MaxApplyInvocations; ordinal++ {
		receipt.Sequence = ordinal
		records = append(records, receipt)
	}
	full, err := json.Marshal(struct {
		Version  int                              `json:"version"`
		Receipts []operationstore.ApplyInvocation `json:"receipts"`
	}{operationstore.InvocationLedgerVersion, records})
	if err != nil {
		t.Fatal(err)
	}
	f.workspace.area.files[operationstore.ApplyInvocationRecordPath] = append(full, '\n')
	// At the cap a settled apply is still read-only. After removal, a fresh
	// apply is refused before it can publish an operation or run an effect.
	settled, err := f.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err != nil || !settled.Settled {
		t.Fatalf("settled apply = %+v (%v)", settled, err)
	}
	destroyed := f.destroy(t)
	if _, err := f.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); firstCode(err) != "operations.retention-full" {
		t.Fatalf("apply past invocation cap = %v", err)
	}
	f.workspace.area.files[operationstore.ApplyInvocationRecordPath] = retained
	status, err = f.service.Status(ctx, request)
	if err != nil || status.History.Current != destroyed || !slices.Equal(status.History.Invocations[0].Operations, []string{id}) {
		t.Fatalf("history after destroy = %+v (%v)", status, err)
	}
	delete(f.workspace.area.files, operationstore.ApplyInvocationRecordPath)
	if _, err := f.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); firstCode(err) != "operations.record-invalid" {
		t.Fatalf("apply over a missing ledger = %v", err)
	}
}

// A failed apply stays continuable however many calls the ledger retains: each
// continuation takes its own receipt past the 256 that bound new work, and a
// fresh apply over the full ledger still refuses before it takes one.
func TestAContinuationIsNeverRefusedByTheApplyLedger(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "artifact-server-lab")
	const continued = 3
	for range continued + 1 {
		h.capability.outcomes = append(h.capability.outcomes, Result{Outcome: reconciliation.OutcomeFailed})
	}
	if result, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil || result.Receipt.Next != "continue-apply" {
		t.Fatalf("failed apply = %+v (%v)", result, err)
	}
	h.workspace.area.mutex.Lock()
	var history struct {
		Version  int                              `json:"version"`
		Receipts []operationstore.ApplyInvocation `json:"receipts"`
	}
	if err := json.Unmarshal(h.workspace.area.files[operationstore.ApplyInvocationRecordPath], &history); err != nil {
		h.workspace.area.mutex.Unlock()
		t.Fatal(err)
	}
	for sequence := 2; sequence <= operationstore.MaxApplyInvocations; sequence++ {
		receipt := history.Receipts[0]
		receipt.Sequence, receipt.EntryPoint, receipt.Preparation = sequence, "apply", nil
		history.Receipts = append(history.Receipts, receipt)
	}
	full, err := json.Marshal(history)
	h.workspace.area.files[operationstore.ApplyInvocationRecordPath] = append(full, '\n')
	h.workspace.area.mutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	for attempt := range continued + 1 {
		result, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
		if result == nil || attempt < continued && result.Receipt.Next != "continue-apply" || attempt == continued && (err != nil || result.Receipt.State != "done") {
			t.Fatalf("continuation %d past the ledger limit = %+v (%v)", attempt+1, result, err)
		}
	}
	h.workspace.area.mutex.Lock()
	err = json.Unmarshal(h.workspace.area.files[operationstore.ApplyInvocationRecordPath], &history)
	h.workspace.area.mutex.Unlock()
	if err != nil || len(history.Receipts) != operationstore.MaxApplyInvocations+continued+1 {
		t.Fatalf("the ledger holds %d receipts (%v)", len(history.Receipts), err)
	}
	if status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName, History: true}); err != nil || len(status.History.Invocations) == 0 {
		t.Fatalf("history past the ledger limit = %+v (%v)", status, err)
	}
	if err := destroyWith(h); err != nil {
		t.Fatal(err)
	}
	h.workspace.area.mutex.Lock()
	before := slices.Clone(h.workspace.area.files[operationstore.ApplyInvocationRecordPath])
	h.workspace.area.mutex.Unlock()
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); firstCode(err) != "operations.retention-full" {
		t.Fatalf("a fresh apply past the ledger limit = %v", err)
	}
	h.workspace.area.mutex.Lock()
	defer h.workspace.area.mutex.Unlock()
	if !slices.Equal(before, h.workspace.area.files[operationstore.ApplyInvocationRecordPath]) {
		t.Fatal("the refused fresh apply took a receipt")
	}
}

func TestHistoryRejectsAnOperationWithMissingInvocationAttribution(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDiffHarness(t, "alpha")
	f.apply(t)
	request := StatusRequest{ContextName: testContextName, History: true}
	f.workspace.area.files[operationstore.ApplyInvocationRecordPath] = []byte("{")
	if _, err := f.service.Status(ctx, request); err == nil {
		t.Fatal("history accepted a malformed invocation ledger")
	}
	delete(f.workspace.area.files, operationstore.ApplyInvocationRecordPath)
	if _, err := f.service.Status(ctx, request); firstCode(err) != "engine.records-damaged" {
		t.Fatalf("history with missing attribution reported %v", err)
	}
	f.destroy(t)
}
