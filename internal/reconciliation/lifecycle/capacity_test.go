package lifecycle

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func capacityRow(t *testing.T, capacity *Capacity, resource string) CapacityRow {
	t.Helper()
	if capacity == nil {
		t.Fatal("status reported no capacity")
	}
	for _, row := range capacity.Rows {
		if row.Resource == resource {
			return row
		}
	}
	t.Fatalf("capacity has no %s row: %+v", resource, capacity.Rows)
	return CapacityRow{}
}

func warnedAbout(capacity *Capacity, label string) bool {
	return slices.ContainsFunc(capacity.Warnings, func(line string) bool { return strings.HasPrefix(line, label+" are at ") })
}

// Status reports what the context retains against each bound and warns once a
// bound is at 80 percent of its limit, and not a receipt before.
func TestStatusShowsCapacityAndWarnsAtEightyPercent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, chainedDefinitions())
	failedApply(t, h)
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil {
		t.Fatal(err)
	}
	if row := capacityRow(t, status.Capacity, "operations"); row.Used != 1 || row.Limit != operationstore.MaxOperations || row.Unit != "count" {
		t.Fatalf("operations after one apply = %+v", row)
	}
	if row := capacityRow(t, status.Capacity, "applyInvocations"); row.Used != 1 || row.Limit != operationstore.MaxApplyInvocations {
		t.Fatalf("apply invocations after one apply = %+v", row)
	}
	if row := capacityRow(t, status.Capacity, "operationBytes"); row.Used <= 0 || row.Limit != operationstore.MaxBytes || row.Unit != "bytes" {
		t.Fatalf("operation area bytes = %+v", row)
	}
	if len(status.Capacity.Warnings) != 0 {
		t.Fatalf("a nearly empty context warned: %q", status.Capacity.Warnings)
	}
	just := operationstore.MaxApplyInvocations * 80 / 100
	fillLedgerTo(t, h, just)
	if status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil || warnedAbout(status.Capacity, "Apply invocations") {
		t.Fatalf("%d of %d apply invocations warned: %q (%v)", just, operationstore.MaxApplyInvocations, status.Capacity.Warnings, err)
	}
	fillLedgerTo(t, h, just+1)
	if status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil || !warnedAbout(status.Capacity, "Apply invocations") {
		t.Fatalf("%d of %d apply invocations did not warn: %+v (%v)", just+1, operationstore.MaxApplyInvocations, status.Capacity, err)
	}
	h.workspace.input = &InputCapacity{Selections: contexts.MaxSelectionReceipts, SelectionLimit: contexts.MaxSelectionReceipts, Revisions: 1, RevisionLimit: 4096}
	if status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil || !warnedAbout(status.Capacity, "Desired selections") ||
		warnedAbout(status.Capacity, "Input revisions") {
		t.Fatalf("a full selection history warned %q (%v)", status.Capacity.Warnings, err)
	}
}

// Status offers no apply the retained-operation bound would refuse: it names
// the exit the refusal names instead, and a context with room in that bound
// keeps the offer it had (B267).
func TestStatusOffersNoApplyTheRetainedOperationBoundRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	destroy := "bootwright destroy --context lab"
	deletion := "bootwright context delete --name lab --purge"
	for _, row := range []struct {
		name    string
		arrange func(*testing.T) *harness
		room    []string
		full    []string
		exit    string
	}{
		{
			name:    "an idle context",
			arrange: func(t *testing.T) *harness { return newPlannedHarness(t, chainedDefinitions()) },
			room:    []string{"bootwright apply --dry-run --context lab", "bootwright apply --context lab"},
			full:    []string{deletion},
			exit:    "delete the context with " + deletion + createdAgain,
		},
		{
			name: "an idle context beside a claim an interrupted apply left",
			arrange: func(t *testing.T) *harness {
				h := newPlannedHarness(t, chainedDefinitions())
				if err := operationstore.New(h.workspace.area, h.workspace.logArea, killClock).Claim(context.Background(), interruptedClaim, reconciliation.Plan{}); err != nil {
					t.Fatal(err)
				}
				return h
			},
			room: []string{"bootwright apply --dry-run --context lab", "bootwright apply --context lab"},
			full: []string{destroy},
			exit: reclaimClaimExit,
		},
		{
			name: "a trimmed context",
			arrange: func(t *testing.T) *harness {
				h := newPlannedHarness(t, chainedDefinitions())
				completeApply(t, h)
				stagedDestroy(t, h, reconciliation.StageClusters)
				return h
			},
			room: []string{"bootwright apply --dry-run --context lab", "bootwright apply --context lab", destroy},
			full: []string{destroy},
			exit: destroyOwnedExit,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := row.arrange(t)
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || !slices.Equal(status.NextSteps, row.room) {
				t.Fatalf("status with room in the operation bound = %q (%v), want %q", status.NextSteps, err, row.room)
			}
			claimed, err := h.service.store(h.workspace.view()).Claimed(ctx)
			if err != nil {
				t.Fatal(err)
			}
			fits := operationstore.MaxOperations - operationstore.AdmissionOperations(reconciliation.Plan{Verb: reconciliation.Apply}) - len(claimed)
			for index := range fits {
				h.workspace.area.directories[fmt.Sprintf("bound-%d", index)] = true
			}
			if status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil || !slices.Equal(status.NextSteps, row.room) {
				t.Fatalf("status with room for exactly one apply = %q (%v), want %q", status.NextSteps, err, row.room)
			}
			h.workspace.area.directories[fmt.Sprintf("bound-%d", fits)] = true
			status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || !slices.Equal(status.NextSteps, row.full) {
				t.Fatalf("status at the retained-operation bound = %q (%v), want %q", status.NextSteps, err, row.full)
			}
			if row.exit != "" {
				refusedAtTheBound(t, h, reconciliation.Apply, row.exit)
			}
		})
	}
}
