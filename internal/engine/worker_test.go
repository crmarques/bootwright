package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/crmarques/bootwright/internal/plan"
)

type markerKey struct{}

type lostCommand struct {
	saved   func() Record
	marked  bool
	worker  *Worker
	answer  Observation
	failure error
}

func (l *lostCommand) Observe(context.Context, plan.Step, Record) (Observation, error) {
	return l.answer, l.failure
}

func (l *lostCommand) Act(ctx context.Context, _ plan.Step, _ Record) error {
	l.marked = ctx.Value(markerKey{}) == "m-1"
	l.worker = l.saved().Worker
	return context.Canceled
}

// Proves: SAFETY-55, SAFETY-60
func TestDispatchRecordsTheWorkerBeforeTheEffect(t *testing.T) {
	ctx := t.Context()
	state := &State{Records: map[string]Record{}}
	d := &lostCommand{answer: Observation{State: "absent", Stopped: true, RetrySafe: true}}
	d.saved = func() Record { return state.Records["Machine/a"] }
	worker := &Worker{Boot: "b", PID: 7, Start: 9, Marker: "m-1"}
	e := Execution{State: state, CheckStopped: func(plan.Step, Record) error { return nil }, Operation: &Operation{ID: "op", Commit: "base", Plan: &plan.Plan{Steps: []plan.Step{{ID: "Machine/a", Request: "a"}}}},
		Drivers: map[string]Driver{"Machine/a": d}, Save: func(*State) error { return nil },
		Dispatch: func(ctx context.Context) (context.Context, *Worker, error) {
			return context.WithValue(ctx, markerKey{}, worker.Marker), worker, nil
		}}
	_ = e.Execute(ctx, e.Preview(ctx, true))
	if !d.marked || d.worker == nil || *d.worker != *worker {
		t.Fatal("the effect ran without its recorded and marked worker", d.marked, d.worker)
	}
	failing := e
	failing.State = &State{Records: map[string]Record{}}
	failing.Dispatch = func(ctx context.Context) (context.Context, *Worker, error) { return ctx, nil, errors.New("no boot id") }
	d.marked, d.worker = false, nil
	if failing.Execute(ctx, failing.Preview(ctx, true)) == nil || d.marked || failing.State.Records["Machine/a"].Outcome != "" {
		t.Fatal("dispatched without a worker identity")
	}
}

// Proves: SAFETY-56, SAFETY-57, SAFETY-61, SAFETY-62, SAFETY-39
func TestAdmittedStopStillWaitsForTheNativeObservation(t *testing.T) {
	ctx := t.Context()
	rec := Record{Object: "OpenShiftCluster/east", Operation: "op-1", Attempt: 1, Outcome: "unknown", StopRequired: true, Request: "a", ApprovedPin: "pin", Creator: "op-1", Worker: &Worker{Boot: "b", PID: 7, Start: 9, Marker: "m"}}
	step := plan.Step{ID: "OpenShiftCluster/east", Object: "OpenShiftCluster/east", Request: "a"}
	state := &State{Last: &Operation{ID: "op-1"}, Records: map[string]Record{step.ID: rec}}
	d := &lostCommand{answer: Observation{State: "partial", Stopped: true, RetrySafe: true, Continuation: "wait", Pin: "pin"}}
	stillRuns := errors.New("safety.unknown-state: attempt 1 of operation op-1 still runs on this controller as process 4242 (ssh)")
	check := stillRuns
	e := Execution{State: state, CheckStopped: func(plan.Step, Record) error { return check }, Operation: &Operation{ID: "op-2", Plan: &plan.Plan{Steps: []plan.Step{step}}}, Drivers: map[string]Driver{step.ID: d}, Save: func(*State) error { return nil }}

	got := e.Preview(ctx, true)[0]
	if got.Decision != "blocked" || got.Reason != "safety.unknown-state" || got.Note != "attempt 1 of operation op-1 still runs on this controller as process 4242 (ssh)" || got.Next != "bootwright operation resume --context <context> --id op-1" {
		t.Fatal("a live worker of the attempt must block with its processes and the resume command", got)
	}
	check = Remedy{Err: errors.New("write the stop proof"), Next: "bootwright explain --code safety.unknown-state"}
	if got = e.Preview(ctx, true)[0]; got.Next != "bootwright explain --code safety.unknown-state" {
		t.Fatal("a remedy of the check replaces the resume command", got)
	}
	check = nil
	if got = e.Preview(ctx, true)[0]; got.Decision != "create" || got.Continuation != "wait" {
		t.Fatal("an install still progressing after an admitted stop must be waited for", got)
	}
	d.failure = errors.New("the installer did not answer")
	if got = e.Preview(ctx, true)[0]; got.Decision != "blocked" || got.Reason != "safety.unknown-state" {
		t.Fatal("an admitted stop ended an unknown state without an answer", got)
	}
	retiring := rec
	retiring.Outcome = "retiring"
	state.Records[step.ID] = retiring
	if got = e.Preview(ctx, true)[0]; got.Decision != "blocked" || got.Next != "bootwright operation resume --context <context> --id op-1" {
		t.Fatal("an unfinished removal must name the resume command", got)
	}
	state.Last.Complete = true
	state.Records[step.ID] = rec
	check = stillRuns
	if got = e.Preview(ctx, true)[0]; got.Decision != "blocked" || got.Next != "" {
		t.Fatal("a finished operation has nothing to resume", got)
	}
}
