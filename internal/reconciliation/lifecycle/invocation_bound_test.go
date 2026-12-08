package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/contextguard"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const (
	ledgerCreatedAgain = ", then create it again with bootwright context init --name lab from its original configuration and input"
	ledgerDestroyFirst = "take back what the context owns with bootwright destroy --context lab, which frees no apply invocation; then "
)

// fillLedger replaces the apply invocation ledger with one that holds the most
// receipts it keeps for new work and returns the ledger it replaced.
func fillLedger(t *testing.T, h *harness) []byte {
	t.Helper()
	return fillLedgerTo(t, h, operationstore.MaxApplyInvocations)
}

func fillLedgerTo(t *testing.T, h *harness, count int) []byte {
	t.Helper()
	retained := h.workspace.area.files[operationstore.ApplyInvocationRecordPath]
	records := make([]operationstore.ApplyInvocation, count)
	for index := range records {
		records[index] = operationstore.ApplyInvocation{
			OwnershipID: h.workspace.area.ContextOwnershipID(),
			Sequence:    index + 1, Revision: testRevision, EntryPoint: "apply", Outcome: operationstore.InvocationSucceeded,
			Started: "2026-11-29T00:00:00Z", Recorded: "2026-11-29T00:00:00Z",
		}
	}
	data, err := json.Marshal(struct {
		Version  int                              `json:"version"`
		Receipts []operationstore.ApplyInvocation `json:"receipts"`
	}{operationstore.InvocationLedgerVersion, records})
	if err != nil {
		t.Fatal(err)
	}
	h.workspace.area.files[operationstore.ApplyInvocationRecordPath] = append(data, '\n')
	return retained
}

// Status offers no apply the ledger limit would refuse: where the apply it
// offered is fresh, it offers the removal and the deletion that frees the
// ledger instead, and where the ledger has room the offer is unchanged. The
// apply that restores a log fault settles and takes no receipt, so the limit
// leaves its offer as it is.
func TestStatusOffersNoApplyTheInvocationLedgerLimitRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	destroy := "bootwright destroy --context lab"
	for _, row := range []struct {
		name    string
		arrange func(*testing.T) *harness
		room    []string
		full    []string
	}{
		{
			name:    "an idle context",
			arrange: func(t *testing.T) *harness { return newPlannedHarness(t, chainedDefinitions()) },
			room:    []string{"bootwright apply --dry-run --context lab", "bootwright apply --context lab"},
			full:    []string{"bootwright context delete --name lab --purge"},
		},
		{
			name: "a completed apply whose log fault a repeated apply restores",
			arrange: func(t *testing.T) *harness {
				h := newPlannedHarness(t, chainedDefinitions())
				id := completeApply(t, h)
				changeOperation(t, h, id, func(record *operationstore.Operation) { record.LogFault = true })
				return h
			},
			room: []string{"bootwright apply --context lab"},
			full: []string{"bootwright apply --context lab"},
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
			full: []string{destroy, "bootwright context delete --name lab --purge --allow-orphans"},
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := row.arrange(t)
			status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || !slices.Equal(status.NextSteps, row.room) {
				t.Fatalf("status with room in the ledger = %q (%v), want %q", status.NextSteps, err, row.room)
			}
			retained := fillLedger(t, h)
			status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName})
			if err != nil || !slices.Equal(status.NextSteps, row.full) {
				t.Fatalf("status at the ledger limit = %q (%v), want %q", status.NextSteps, err, row.full)
			}
			if command := row.full[len(row.full)-1]; strings.HasPrefix(command, "bootwright context delete") {
				requireGuardAdmitsAs(t, h, command)
			} else if !slices.Equal(row.full, row.room) {
				t.Fatalf("the last step at the ledger limit is %q, want the deletion", command)
			}
			if len(retained) != 0 {
				h.workspace.area.files[operationstore.ApplyInvocationRecordPath] = retained
			} else {
				delete(h.workspace.area.files, operationstore.ApplyInvocationRecordPath)
			}
		})
	}
}

// A failed apply's continuation passes the limit of new work up to the hard
// ceiling, so status still offers it at the limit and offers the removal and
// the deletion only at the ceiling.
func TestStatusOffersAContinuationUntilTheLedgerCeiling(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, chainedDefinitions())
	failedApply(t, h)
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil || !slices.Contains(status.NextSteps, "bootwright apply --context lab") {
		t.Fatalf("status after a failed apply = %q (%v)", status.NextSteps, err)
	}
	room := status.NextSteps
	fillLedger(t, h)
	if status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil || !slices.Equal(status.NextSteps, room) {
		t.Fatalf("status at the ledger limit = %q (%v), want %q", status.NextSteps, err, room)
	}
	fillLedgerTo(t, h, operationstore.MaxInvocationReceipts)
	full := []string{"bootwright destroy --context lab", "bootwright context delete --name lab --purge --allow-orphans"}
	if status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName}); err != nil || !slices.Equal(status.NextSteps, full) {
		t.Fatalf("status at the ledger ceiling = %q (%v), want %q", status.NextSteps, err, full)
	}
	requireGuardAdmitsAs(t, h, full[1])
}

// requireGuardAdmitsAs holds a deletion command to the one the context guard
// admits over the evidence the harness holds: a plain one only over evidence
// it reads as pristine.
func requireGuardAdmitsAs(t *testing.T, h *harness, command string) {
	t.Helper()
	disposition, err := (contextguard.Guard{}).Check(context.Background(), h.workspace.evidence, nil)
	if err != nil {
		t.Fatal(err)
	}
	if plain := !strings.HasSuffix(command, " --allow-orphans"); plain != disposition.Dispose {
		t.Fatalf("the deletion %q is not the one the guard, granting %+v, admits", command, disposition)
	}
}

// A refusal at the ledger limit, over a history a hold keeps from
// compaction, names the exits that exist, and says that a destroy frees no
// apply invocation: over evidence that reads as pristine the
// deletion and the init after it, over evidence that does not the destroy that
// takes back what the context owns before that deletion, and over evidence the
// guard cannot read the acknowledged deletion, followed by the init of another
// name because the deletion abandons what the name reads as its own. Each exit
// followed as named leads out of the limit.
func TestTheInvocationLedgerLimitNamesExitsThatFreeIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	refused := func(t *testing.T, h *harness) diagnostics.Diagnostic {
		t.Helper()
		_, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
		reported := diagnostics.Of(err)
		if len(reported) != 1 || reported[0].Code != "operations.retention-full" || !strings.Contains(reported[0].Message, "the maximum number of apply invocations") {
			t.Fatalf("the apply at the ledger limit = %+v (%v)", reported, err)
		}
		return reported[0]
	}
	t.Run("over pristine evidence", func(t *testing.T) {
		h := newPlannedHarness(t, chainedDefinitions())
		keepHistory(h, keptHistory{})
		completeApply(t, h)
		if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
			t.Fatal(err)
		}
		fillLedger(t, h)
		remedy := plainDeletion + ledgerCreatedAgain
		if got := refused(t, h).Remediation; got != remedy {
			t.Fatalf("the remedy is %q, want %q", got, remedy)
		}
		requireDeletionAdmitted(t, h, remedy)
		recreate(t, h)
		requireApplied(t, h)
	})
	t.Run("over a trimmed context", func(t *testing.T) {
		h := newPlannedHarness(t, chainedDefinitions())
		keepHistory(h, keptHistory{})
		completeApply(t, h)
		stagedDestroy(t, h, reconciliation.StageClusters)
		fillLedger(t, h)
		remedy := ledgerDestroyFirst + plainDeletion + ledgerCreatedAgain
		if got := refused(t, h).Remediation; got != remedy {
			t.Fatalf("the remedy is %q, want %q", got, remedy)
		}
		if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
			t.Fatalf("the destroy the remedy named: %v", err)
		}
		if got := refused(t, h).Remediation; got != plainDeletion+ledgerCreatedAgain {
			t.Fatalf("the remedy after the destroy is %q", got)
		}
		requireGuardAdmitsAs(t, h, "bootwright context delete --name lab --purge")
		recreate(t, h)
		requireApplied(t, h)
	})
	t.Run("over evidence the guard cannot read", func(t *testing.T) {
		h := newHarness(t, "alpha")
		h.workspace.evidence = []byte("{")
		view := h.workspace.view()
		if exit, want := ledgerExit(view), unlistedDeletion+createdElsewhere; exit != want {
			t.Fatalf("the exit over unreadable evidence is %q, want %q", exit, want)
		}
	})
}
