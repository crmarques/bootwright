package lifecycle

import (
	"context"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// Status over a removal whose source plan is lost reads the removal, shows
// the rows only that plan would explain as unknown, names the operation's
// damaged records with their exit and offers only the deletion it names, while
// destroy still refuses over them with the same record refusal.
func TestStatusReadsARemovalWhoseSourcePlanIsLost(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, chainedDefinitions())
	applyChained(t, h, nil)
	source := currentOperation(t, h)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("a removal whose block failed reported success")
	}
	h.capability.outcomes = nil
	removal := currentOperation(t, h)
	lose(h, path.Join(source, "plan.json"))
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil {
		t.Fatalf("status over a lost source plan failed: %#v", diagnostics.Of(err))
	}
	if status.Lifecycle == nil || status.Lifecycle.Operation != removal || len(status.Damaged) != 1 {
		t.Fatalf("status read %+v with damage %+v", status.Lifecycle, status.Damaged)
	}
	damage := status.Damaged[0]
	if damage.Scope != contexts.OperationRecordDamage || damage.Subject != source || damage.Code != "operations.record-invalid" || damage.Message != "the records of operation "+source+", the source of operation "+removal+", cannot be read: the named lifecycle operation has no frozen plan" || !strings.Contains(damage.Exit, "bootwright context delete --name lab --purge") {
		t.Fatalf("the records damage = %+v", damage)
	}
	if !slices.Equal(status.NextSteps, []string{abandonContext}) {
		t.Fatalf("status offers %q, want only the deletion", status.NextSteps)
	}
	_, err = h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "operations.record-invalid" {
		t.Fatalf("the destroy over the lost source plan = %v %#v", err, reported)
	}
	uncompiled(h)
	both, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil || len(both.Damaged) != 2 || both.Damaged[0].Scope != contexts.RevisionDamage || both.Damaged[0].Exit != damage.Exit {
		t.Fatalf("revision and records damage = %+v (%v), want the revision's exit to defer to %q", both.Damaged, err, damage.Exit)
	}
}

// Only records damage degrades status: a busy lease and a cancelled read
// still fail it.
func TestStatusStillFailsOnANonRecordsError(t *testing.T) {
	t.Parallel()
	for _, err := range []error{
		diagnostics.NewFailureWithRemediation("context.busy", "context storage is busy", "", "wait for the other bootwright command to finish"),
		context.Canceled,
	} {
		if _, damaged := recordsDamage("op-1", err); damaged {
			t.Fatalf("%v read as records damage", err)
		}
	}
	if _, damaged := recordsDamage("op-1", engineRecordsDamaged.Fail("the source plan is missing", "")); !damaged {
		t.Fatal("engine.records-damaged did not read as records damage")
	}
}
