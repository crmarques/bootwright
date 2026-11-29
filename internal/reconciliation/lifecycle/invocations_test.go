package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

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

func TestApplyInvocationLimitsLeaveDestroyAvailable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDiffHarness(t, "alpha")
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
	}{1, records})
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
