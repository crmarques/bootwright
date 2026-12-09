package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type journalTransaction struct {
	Transaction
	area operationstore.Area
}

func (t journalTransaction) WriteContextJournal(_ context.Context, write func(operationstore.Area) error) error {
	return write(t.area)
}

func TestDayTwoActionJournalsTheVerifiedActorBeforeTheEffect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	area := newArea()
	clock := func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	actor := operationstore.JournalActor{UID: 2400, Login: "operator"}
	recorder := journalRecorder{
		build: Executable{SHA256: strings.Repeat("a", 64)}, clock: clock, entropy: func(p []byte) (int, error) { return len(p), nil },
		actor: func(context.Context) (operationstore.JournalActor, error) { return actor, nil },
	}
	journal := operationstore.NewJournal(area, clock)
	admission := operationstore.JournalAdmission{
		Verb: "sign-on-resume", Scope: operationstore.JournalScope{Clusters: []string{"example"}},
		Confirmation: "interactive",
	}
	effect := errors.New("effect did not complete")
	err := recorder.recordAction(ctx, journalTransaction{area: area}, admission, func() error {
		_, receipts, err := journal.Receipts(ctx)
		if err != nil || len(receipts) != 1 || receipts[0].Admission.Actor != actor ||
			receipts[0].Admission.Scope.Clusters[0] != "example" || receipts[0].Outcome != operationstore.InvocationOpen {
			t.Fatalf("the action ran without its admission: %+v (%v)", receipts, err)
		}
		return effect
	})
	if !errors.Is(err, effect) {
		t.Fatalf("the journal changed the effect result: %v", err)
	}
	_, receipts, err := journal.Receipts(ctx)
	if err != nil || len(receipts) != 1 || receipts[0].Outcome != operationstore.InvocationFailed {
		t.Fatalf("the journal lost the terminal outcome: %+v (%v)", receipts, err)
	}
}

func TestDayTwoActionCanProceedWithoutJournalAttribution(t *testing.T) {
	t.Parallel()
	area := newArea()
	recorder := journalRecorder{actor: func(context.Context) (operationstore.JournalActor, error) {
		return operationstore.JournalActor{}, errors.New("invoking account could not be resolved")
	}}
	called := false
	err := recorder.recordAction(context.Background(), journalTransaction{area: area}, operationstore.JournalAdmission{}, func() error {
		called = true
		return nil
	})
	if err != nil || !called || len(area.files) != 0 {
		t.Fatalf("an unreadable actor changed the action or recorded a fallback identity: %v", err)
	}
}

func TestAdmittedApplyAndDestroyEachCloseTheirInvocationJournal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, nestedDefinitions())
	h.workspace.journal = newArea()
	actor := operationstore.JournalActor{UID: 2400, Login: "operator"}
	h.reconfigure(func(config *TestConfig) {
		config.Options.JournalActor = func(context.Context) (operationstore.JournalActor, error) { return actor, nil }
	})
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	journal := operationstore.NewJournal(h.workspace.journal, h.service.options.Clock.Now)
	_, receipts, err := journal.Receipts(ctx)
	if err != nil || len(receipts) != 2 {
		t.Fatalf("journal of both invocations = %+v (%v)", receipts, err)
	}
	for i, want := range []string{"apply", "destroy"} {
		receipt := receipts[i]
		if receipt.Admission.Verb != want || receipt.Admission.Actor != actor ||
			receipt.Admission.Confirmation != "unattended" || receipt.Outcome != operationstore.InvocationSucceeded {
			t.Fatalf("the %s receipt is incomplete: %+v", want, receipt)
		}
	}
}

// Each admission draws its own nonce, so two admissions with equal values
// still differ.
func TestEveryJournalAdmissionDrawsADistinctNonce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha")
	journalled(t, h)
	for range 2 {
		if result, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil || !result.Settled {
			t.Fatalf("settled destroy = %+v (%v)", result, err)
		}
	}
	nonces := map[string]bool{}
	for _, slot := range []string{"event-1.json", "event-3.json"} {
		var event struct {
			Nonce string `json:"nonce"`
		}
		if err := json.Unmarshal(h.workspace.journal.files[slot], &event); err != nil || event.Nonce == "" || event.Nonce == strings.Repeat("0", 64) {
			t.Fatalf("%s carries nonce %q (%v)", slot, event.Nonce, err)
		}
		nonces[event.Nonce] = true
	}
	if len(nonces) != 2 {
		t.Fatalf("two admissions share one nonce: %v", nonces)
	}
}

func TestJournalAuthorizationProjectsKindsAndTargetsWithoutValues(t *testing.T) {
	t.Parallel()
	got := journalAuthorization([]string{"data-loss=0000000000000000"}, []string{"disk-pin"}, []string{"node-four", "node-four"}, eraseRelaxing{
		methods:    map[string]string{"node-one": Abandon, "node-two": EraseRetain},
		poweredOff: map[string]bool{"node-three": true},
	})
	want := []operationstore.JournalAuthorization{
		{Kind: "data-loss"}, {Kind: "rebind", Target: "disk-pin"}, {Kind: "rollback", Target: "node-four"}, {Kind: "abandon", Target: "node-one"},
		{Kind: "erase", Target: "node-two"}, {Kind: "powered-off", Target: "node-three"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("authorization projection = %+v, want %+v", got, want)
	}
}

func TestBoundedRunsJournalOneAdmissionAndOneOutcome(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, nestedDefinitions())
	h.workspace.journal = newArea()
	actor := operationstore.JournalActor{UID: 2400, Login: "operator"}
	h.reconfigure(func(config *TestConfig) {
		config.Options.JournalActor = func(context.Context) (operationstore.JournalActor, error) { return actor, nil }
	})
	journal := h.service.NewBoundedJournal(operationstore.JournalAdmission{
		Verb: "power-off", Scope: operationstore.JournalScope{Machines: []string{"first", "second"}}, Confirmation: "unattended",
	})
	view, release := h.workspace.held(false, true)
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() { journal.admit(ctx, view) })
	}
	workers.Wait()
	release()
	journal.Finish(ctx, errors.New("one Machine did not settle"))
	_, receipts, err := operationstore.NewJournal(h.workspace.journal, h.service.options.Clock.Now).Receipts(ctx)
	if err != nil || len(receipts) != 1 || receipts[0].Admission.Actor != actor ||
		receipts[0].Outcome != operationstore.InvocationFailed || !slices.Equal(receipts[0].Admission.Scope.Machines, []string{"first", "second"}) {
		t.Fatalf("bounded invocation journal = %+v (%v)", receipts, err)
	}
}

// A command that takes the context lease exclusively after a bounded run's
// last worker released it never costs that run its closing event.
func TestABoundedRunClosesItsJournalBesideAnExclusiveLeaseHolder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, nestedDefinitions())
	h.workspace.journal = newArea()
	h.reconfigure(func(config *TestConfig) {
		config.Options.JournalActor = func(context.Context) (operationstore.JournalActor, error) {
			return operationstore.JournalActor{UID: 2400, Login: "operator"}, nil
		}
	})
	journal := h.service.NewBoundedJournal(operationstore.JournalAdmission{
		Verb: "power-off", Scope: operationstore.JournalScope{Machines: []string{"first"}}, Confirmation: "unattended",
	})
	view, release := h.workspace.held(false, true)
	journal.admit(ctx, view)
	release()
	h.workspace.leaseHeld = true
	journal.Finish(ctx, nil)
	_, receipts, err := operationstore.NewJournal(h.workspace.journal, h.service.options.Clock.Now).Receipts(ctx)
	if err != nil || len(receipts) != 1 || receipts[0].Outcome != operationstore.InvocationSucceeded {
		t.Fatalf("the closing event was lost beside an exclusive lease holder: %+v (%v)", receipts, err)
	}
}

// An apply whose closing transaction meets an exclusive lease holder still
// records its outcome.
func TestAnApplyClosesItsJournalBesideAnExclusiveLeaseHolder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha")
	journalled(t, h)
	h.workspace.leaseHeld = true
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	_, receipts, err := operationstore.NewJournal(h.workspace.journal, h.service.options.Clock.Now).Receipts(ctx)
	if err != nil || len(receipts) != 1 || receipts[0].Outcome != operationstore.InvocationSucceeded {
		t.Fatalf("the apply's closing event was lost beside an exclusive lease holder: %+v (%v)", receipts, err)
	}
}

// A failed apply's offered continuation repeats its stage selection, and once
// other commands compacted the admission that chose it, status offers only a
// preview rather than a silently widened apply.
func TestACompactedSelectionIsNeverWidenedIntoTheOfferedApply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, nestedDefinitions())
	journalled(t, h)
	h.capability.outcomes = append(h.capability.outcomes, Result{Outcome: reconciliation.OutcomeFailed})
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Stages: []string{"infrastructure-services"}}); err == nil {
		t.Fatal("the failing apply succeeded")
	}
	offered := func() []string {
		t.Helper()
		status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
		if err != nil {
			t.Fatal(err)
		}
		return status.NextSteps
	}
	applies := func(steps []string) []string {
		return slices.DeleteFunc(slices.Clone(steps), func(step string) bool { return !strings.HasPrefix(step, "bootwright apply ") })
	}
	before := applies(offered())
	if len(before) == 0 || !strings.Contains(before[0], "--stage infrastructure-services") {
		t.Fatalf("the continuation lost its selection: %q", before)
	}
	for range 256 {
		journal := h.service.NewBoundedJournal(operationstore.JournalAdmission{
			Verb: "power-on", Scope: operationstore.JournalScope{Machines: []string{"first"}}, Confirmation: "not-required",
		})
		view, release := h.workspace.held(false, true)
		journal.admit(ctx, view)
		release()
		journal.Finish(ctx, nil)
	}
	for _, step := range applies(offered()) {
		if !strings.Contains(step, "--stage infrastructure-services") && !strings.HasSuffix(step, " --dry-run") {
			t.Fatalf("status offers a widened apply once the selection was compacted: %q", step)
		}
	}
}

func TestSettledDestroyJournalsWithoutInventingConfirmation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, nestedDefinitions())
	h.workspace.journal = newArea()
	h.reconfigure(func(config *TestConfig) {
		config.Options.JournalActor = func(context.Context) (operationstore.JournalActor, error) {
			return operationstore.JournalActor{UID: 2400, Login: "operator"}, nil
		}
	})
	if result, err := h.service.Destroy(ctx, DestroyRequest{ContextName: "lab"}); err != nil || result == nil || !result.Settled {
		t.Fatalf("destroy over pristine evidence did not settle: %+v (%v)", result, err)
	}
	_, receipts, err := operationstore.NewJournal(h.workspace.journal, h.service.options.Clock.Now).Receipts(ctx)
	if err != nil || len(receipts) != 1 || receipts[0].Admission.Verb != "destroy" ||
		receipts[0].Outcome != operationstore.InvocationSucceeded || receipts[0].Admission.Confirmation != "not-required" {
		t.Fatalf("settled destroy journal = %+v (%v)", receipts, err)
	}
}

func TestRecoveredFinalizationJournalDoesNotAdmitTheFollowingApply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, later := range []struct {
		name string
		fail bool
		want operationstore.InvocationOutcome
	}{
		{"recovery fails", true, operationstore.InvocationFailed},
		{"later apply is not confirmed", false, operationstore.InvocationSucceeded},
	} {
		t.Run(later.name, func(t *testing.T) {
			run := killedAt(ctx, t, []reconciliation.Verb{reconciliation.Apply}, reconciliation.Destroy, "release secret binding#1")
			service, _ := run.repairing()
			workspace := run.snapshot.workspace
			workspace.journal = newArea()
			if later.fail {
				run.snapshot.binder.releaseErr = errors.New("the custody store refused the release")
			}
			service = service.reconfigured(func(c *TestConfig) {
				c.Options.Confirmer = unanswered
				c.Options.JournalActor = func(context.Context) (operationstore.JournalActor, error) {
					return operationstore.JournalActor{UID: 2400, Login: "operator"}, nil
				}
			})
			if _, err := service.Apply(ctx, ApplyRequest{ContextName: testContextName, Authorizations: dataLoss()}); err == nil {
				t.Fatal("an unconfirmed apply was admitted")
			}
			_, receipts, err := operationstore.NewJournal(workspace.journal, service.options.Clock.Now).Receipts(ctx)
			if err != nil || len(receipts) != 1 || receipts[0].Admission.Phase != "finalization" || receipts[0].Outcome != later.want ||
				receipts[0].Admission.Confirmation != "not-required" || len(receipts[0].Admission.Authorization) != 0 {
				t.Fatalf("recovery was lost or attributed to a later apply: %+v (%v)", receipts, err)
			}
		})
	}
}
