package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func journalled(t *testing.T, h *harness) operationstore.JournalActor {
	t.Helper()
	h.workspace.journal = newArea()
	actor := operationstore.JournalActor{UID: 2400, Login: "operator"}
	h.reconfigure(func(config *TestConfig) {
		config.Options.JournalActor = func(context.Context) (operationstore.JournalActor, error) { return actor, nil }
	})
	return actor
}

// A failed apply stays continuable however many calls came before: past the
// journal's window every continuation is admitted, history reads the earliest
// attributions as compacted instead of refusing, and the removal and a fresh
// apply after it are each attributed to their own admission.
func TestAFailedApplyStaysContinuablePastTheJournalWindow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "artifact-server-lab")
	actor := journalled(t, h)
	keepHistory(h, keptHistory{})
	const calls = 260
	for range calls - 1 {
		h.capability.outcomes = append(h.capability.outcomes, Result{Outcome: reconciliation.OutcomeFailed})
	}
	for call := range calls {
		result, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
		if result == nil || call < calls-1 && result.Receipt.Next != "continue-apply" || call == calls-1 && (err != nil || result.Receipt.State != "done") {
			t.Fatalf("call %d = %+v (%v)", call+1, result, err)
		}
	}
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName, History: true})
	if err != nil {
		t.Fatal(err)
	}
	history := status.History
	if history.InvocationHorizon != calls-255 || len(history.Invocations) != 256 {
		t.Fatalf("the journal retains from %d, %d commands", history.InvocationHorizon, len(history.Invocations))
	}
	applied := history.Operations[0]
	if attempts := applied.Blocks[0].Attempts; len(attempts) != calls || attempts[0].Invocation != 1 || attempts[calls-1].Invocation != calls {
		t.Fatalf("attempts of %s are not attributed to each call: %+v", applied.ID, attempts)
	}
	last := history.Invocations[len(history.Invocations)-1]
	if last.Receipt.Admission.Actor != actor || last.Receipt.Outcome != operationstore.InvocationSucceeded ||
		last.Receipt.Admission.Operation != applied.ID || !slices.Equal(last.Operations, []string{applied.ID}) {
		t.Fatalf("the last continuation reads %+v", last)
	}
	if err := destroyWith(h); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("a fresh apply after %d calls and a destroy = %v", calls+1, err)
	}
	status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName, History: true})
	if err != nil {
		t.Fatal(err)
	}
	verbs := []string{}
	for _, invocation := range status.History.Invocations[len(status.History.Invocations)-2:] {
		if len(invocation.Operations) != 1 || invocation.Receipt.Outcome != operationstore.InvocationSucceeded {
			t.Fatalf("command %+v names no operation of its own", invocation)
		}
		verbs = append(verbs, invocation.Receipt.Admission.Verb)
	}
	if !slices.Equal(verbs, []string{"destroy", "apply"}) {
		t.Fatalf("the last commands are %v", verbs)
	}
}

// A journal that cannot record a command never changes what the command does:
// an apply whose outcome event fails still succeeds, its admission reads as
// outcome-unrecorded, and once another command is admitted, as interrupted.
func TestAnUnrecordedOutcomeReadsInterruptedOnceAnotherCommandFollows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha")
	journalled(t, h)
	h.workspace.journal.fail["write event-2.json"] = errors.New("interrupted")
	if result, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil || result.Receipt.State != "done" {
		t.Fatalf("an apply whose outcome event failed = %+v (%v)", result, err)
	}
	delete(h.workspace.journal.fail, "write event-2.json")
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName, History: true})
	if err != nil || len(status.History.Invocations) != 1 || status.History.Invocations[0].Receipt.Outcome != operationstore.InvocationOpen ||
		status.History.Invocations[0].Receipt.Interrupted {
		t.Fatalf("history = %+v (%v), want one open admission", status.History, err)
	}
	if err := destroyWith(h); err != nil {
		t.Fatal(err)
	}
	status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName, History: true})
	if err != nil || len(status.History.Invocations) != 2 || !status.History.Invocations[0].Receipt.Interrupted {
		t.Fatalf("history after a later command = %+v (%v)", status.History, err)
	}
}

// An operation that names a journal admission of another verb is listed as a
// contradiction, never attributed to it and never refused.
func TestHistoryListsAnOperationNamingAnAdmissionOfAnotherVerb(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha")
	journalled(t, h)
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if err := destroyWith(h); err != nil {
		t.Fatal(err)
	}
	applied, _ := durableOperation(t, h)
	if applied.Verb == reconciliation.Destroy {
		applied = readOperation(t, h, applied.Source)
	}
	target := applied.ID + "/operation.json"
	h.workspace.area.mutex.Lock()
	h.workspace.area.files[target] = bytes.Replace(h.workspace.area.files[target], []byte(`"invocation":1,`), []byte(`"invocation":2,`), 1)
	h.workspace.area.mutex.Unlock()
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName, History: true})
	if err != nil {
		t.Fatalf("history over a misattributed operation refused: %v", err)
	}
	want := "operation " + applied.ID + " (apply) names command #2, whose admission event-3.json records destroy"
	if !slices.Contains(status.History.Contradictions, want) {
		t.Fatalf("contradictions = %q, want %q", status.History.Contradictions, want)
	}
	for _, invocation := range status.History.Invocations {
		if invocation.Receipt.Sequence == 2 && slices.Contains(invocation.Operations, applied.ID) {
			t.Fatalf("the destroy's admission is attributed the apply %s", applied.ID)
		}
	}
}

// A journal history cannot read at all is listed, and the rest of history
// still reads.
func TestHistoryListsAnUnreadableJournal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha")
	journalled(t, h)
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.workspace.journal.mutex.Lock()
	h.workspace.journal.files["event-1.json"] = []byte("{")
	h.workspace.journal.mutex.Unlock()
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName, History: true})
	if err != nil {
		t.Fatalf("history over a damaged journal refused: %v", err)
	}
	if len(status.History.Operations) == 0 || !slices.ContainsFunc(status.History.Contradictions, func(found string) bool {
		return strings.HasPrefix(found, "event-1.json cannot be read")
	}) {
		t.Fatalf("history = %d operations, contradictions %q", len(status.History.Operations), status.History.Contradictions)
	}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	status, err = h.service.Status(ctx, StatusRequest{ContextName: testContextName, History: true})
	if err != nil || len(status.History.Invocations) == 0 || status.History.Invocations[len(status.History.Invocations)-1].Receipt.Sequence != 2 {
		t.Fatalf("an admission after the damage reads %+v (%v)", status.History, err)
	}
}
