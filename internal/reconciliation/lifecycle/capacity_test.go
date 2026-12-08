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
	if row := capacityRow(t, status.Capacity, "operationBytes"); row.Used <= 0 || row.Limit != operationstore.MaxBytes-operationstore.ReservedBytes || row.Unit != "bytes" {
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
	h.workspace.input = &InputCapacity{Selections: 1, SelectionLimit: contexts.MaxSelectionReceipts, Revisions: 4000, RevisionLimit: 4096}
	pristine, err := reconciliation.InitialMutationRecord().Bytes()
	if err != nil {
		t.Fatal(err)
	}
	protected := h.workspace.evidence
	h.workspace.evidence = pristine
	if status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil || warnedAbout(status.Capacity, "Input revisions") {
		t.Fatalf("revisions a pristine context collects warned: %q (%v)", status.Capacity.Warnings, err)
	}
	h.workspace.evidence = protected
	if status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil || !warnedAbout(status.Capacity, "Input revisions") {
		t.Fatalf("revisions a protected context keeps did not warn: %q (%v)", status.Capacity.Warnings, err)
	}
	h.workspace.input = &InputCapacity{Selections: contexts.MaxSelectionReceipts, SelectionLimit: contexts.MaxSelectionReceipts, Revisions: 1, RevisionLimit: 4096}
	if status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil || !warnedAbout(status.Capacity, "Desired selections") ||
		warnedAbout(status.Capacity, "Input revisions") {
		t.Fatalf("a full selection history warned %q (%v)", status.Capacity.Warnings, err)
	}
}

// Status offers no apply the operation area would refuse, at any of the three
// bounds the admission of a fresh apply checks, and names the exit the refusal
// names instead; a context with room keeps the offer it had (B267). Where a
// removal does not fit either, the deletion is the only exit, and the refusal
// names it too. Beside a claim an interrupted apply left, status still offers
// the destroy that reclaims it, while the apply itself reclaims it before it
// claims and completes.
func TestStatusOffersNoApplyTheRetainedOperationBoundRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	destroy := "bootwright destroy --context lab"
	deletion := "bootwright context delete --name lab --purge"
	idle := func(t *testing.T) *harness { return newPlannedHarness(t, chainedDefinitions()) }
	applyOffer := []string{"bootwright apply --dry-run --context lab", "bootwright apply --context lab"}
	for _, row := range []struct {
		name    string
		arrange func(*testing.T) *harness
		bound   string
		room    []string
		full    []string
		exit    string
	}{
		{"an idle context", idle, "directories", applyOffer, []string{deletion}, "delete the context with " + deletion + createdAgain},
		{"an idle context whose area holds too many bytes", idle, "bytes", applyOffer, []string{deletion}, "delete the context with " + deletion + createdAgain},
		{"an idle context whose area holds too many entries", idle, "entries", applyOffer, []string{deletion}, "delete the context with " + deletion + createdAgain},
		{
			name: "an idle context beside a claim an interrupted apply left",
			arrange: func(t *testing.T) *harness {
				h := idle(t)
				if err := operationstore.New(h.workspace.area, h.workspace.logArea, killClock).Claim(context.Background(), interruptedClaim, reconciliation.Plan{}); err != nil {
					t.Fatal(err)
				}
				return h
			},
			bound: "directories", room: applyOffer, full: []string{destroy},
		},
		{
			name: "a trimmed context",
			arrange: func(t *testing.T) *harness {
				h := idle(t)
				completeApply(t, h)
				stagedDestroy(t, h, reconciliation.StageClusters)
				return h
			},
			bound: "directories", room: append(slices.Clone(applyOffer), destroy), full: []string{destroy}, exit: destroyOwnedExit,
		},
		{
			name: "a trimmed context with no room for a removal",
			arrange: func(t *testing.T) *harness {
				h := idle(t)
				completeApply(t, h)
				stagedDestroy(t, h, reconciliation.StageClusters)
				return h
			},
			bound: "removal", full: []string{deletion + " --allow-orphans"},
			exit: "delete the context with " + deletion + " --allow-orphans, which abandons what it may still own" + createdElsewhere,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := row.arrange(t)
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if row.room != nil && (err != nil || !slices.Equal(status.NextSteps, row.room)) {
				t.Fatalf("status with room in the operation area = %q (%v), want %q", status.NextSteps, err, row.room)
			}
			used, err := h.service.store(h.workspace.view()).CapacityUsage(ctx)
			if err != nil {
				t.Fatal(err)
			}
			area := h.workspace.area
			fresh := reconciliation.Plan{Verb: reconciliation.Apply}
			switch row.bound {
			case "directories":
				fits := operationstore.MaxOperations - operationstore.AdmissionOperations(fresh) - used.Operations
				for index := range fits {
					area.directories[fmt.Sprintf("bound-%d", index)] = true
				}
				h.requireOffer(t, row.room)
				area.directories[fmt.Sprintf("bound-%d", fits)] = true
			case "bytes":
				planned, err := reconciliation.NewPlan(reconciliation.Apply, nil)
				if err != nil {
					t.Fatal(err)
				}
				envelope, err := operationstore.ClaimRegistrationBytes(planned)
				if err != nil {
					t.Fatal(err)
				}
				fits := operationstore.MaxBytes - operationstore.AdmissionBytes(fresh, 0) - int64(envelope) - used.Bytes
				area.files["filled/output"] = make([]byte, fits)
				h.requireOffer(t, row.room)
				area.files["filled/more"] = []byte{0}
			case "entries":
				fits := operationstore.MaxEntries - operationstore.AdmissionEntries(fresh) - areaEntries(area, "") - 1
				for index := range fits {
					area.files[fmt.Sprintf("filled/record-%d", index)] = nil
				}
				h.requireOffer(t, row.room)
				area.files["filled/more"] = nil
			case "removal":
				for index := range operationstore.MaxOperations - used.Operations {
					area.directories[fmt.Sprintf("bound-%d", index)] = true
				}
			}
			status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || !slices.Equal(status.NextSteps, row.full) {
				t.Fatalf("status at the bound = %q (%v), want %q", status.NextSteps, err, row.full)
			}
			if row.exit == "" {
				requireApplied(t, h)
				return
			}
			refusedAtTheBound(t, h, reconciliation.Apply, row.exit)
		})
	}
}

func (h *harness) requireOffer(t *testing.T, want []string) {
	t.Helper()
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: testContextName})
	if want != nil && (err != nil || !slices.Equal(status.NextSteps, want)) {
		t.Fatalf("status with room for exactly one apply = %q (%v), want %q", status.NextSteps, err, want)
	}
}
