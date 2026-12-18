package engine

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/plan"
)

type fixture struct {
	state     string
	calls     int
	loseReply bool
	working   bool
}

func (f *fixture) Observe(ctx context.Context, s plan.Step, rec Record) (Observation, error) {
	return Observation{State: f.state, Identity: s.ID, Verified: f.state == "present", Stopped: !f.working && f.state != "unknown", RetrySafe: f.working}, nil
}
func (f *fixture) Act(ctx context.Context, s plan.Step, rec Record) error {
	f.calls++
	if f.loseReply {
		f.state = "unknown"
		return errors.New("reply lost")
	}
	f.state = "present"
	return nil
}

func operation() Execution {
	p := &plan.Plan{Steps: []plan.Step{{ID: "a", Request: "1"}, {ID: "b", Request: "2", Needs: []string{"a"}}, {ID: "c", Request: "3"}}}
	return Execution{State: &State{}, Operation: &Operation{ID: "op", Commit: "base", Plan: p}, Drivers: map[string]Driver{
		"a": &fixture{state: "absent", loseReply: true}, "b": &fixture{state: "absent"}, "c": &fixture{state: "absent"},
	}, Save: func(*State) error { return nil }}
}

// Proves: ARCHITECTURE-4, ARCHITECTURE-S2
func TestRecoverLostReply(t *testing.T) {
	ctx := t.Context()
	e := operation()
	if e.Execute(ctx, e.Preview(ctx, true)) == nil {
		t.Fatal("lost reply succeeded")
	}
	if e.State.Records["a"].Outcome != "unknown" || e.State.Records["b"].Outcome != "" || e.State.Records["c"].Outcome != "done" {
		t.Fatal(e.State.Records)
	}
	first := e.Drivers["a"].(*fixture)
	// A provider may briefly report a missing or partial resource
	// while its original worker is still making progress.
	first.working = true
	for _, phase := range []string{"absent", "partial"} {
		first.state = phase
		if e.Execute(ctx, e.Preview(ctx, true)) == nil || first.calls != 1 || e.State.Records["a"].Outcome != "unknown" || e.Drivers["b"].(*fixture).calls != 0 {
			t.Fatal("retried with a running worker", phase)
		}
	}
	first.working = false
	first.state = "present"
	if err := e.Execute(ctx, e.Preview(ctx, true)); err != nil {
		t.Fatal(err)
	}
	for _, d := range e.Drivers {
		if d.(*fixture).calls != 1 {
			t.Fatal("repeated effect")
		}
	}
}

// Proves: ARCHITECTURE-4
func TestFailClosed(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []string{"missing", "write", "foreign", "unknown", "partial"} {
		t.Run(tc, func(t *testing.T) {
			e := operation()
			first := e.Drivers["a"].(*fixture)
			switch tc {
			case "missing":
				delete(e.Drivers, "c")
			case "write":
				e.Save = func(s *State) error {
					if s.Records["a"].Outcome == "unknown" {
						return errors.New("disk full")
					}
					return nil
				}
			default:
				first.state = tc
			}
			if e.Execute(ctx, e.Preview(ctx, true)) == nil || first.calls != 0 {
				t.Fatal("unsafe invocation")
			}
		})
	}
}

type rendezvous struct {
	fixture
	started chan struct{}
	other   chan struct{}
}

func (f *rendezvous) Act(ctx context.Context, s plan.Step, r Record) error {
	close(f.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-f.other:
		return f.fixture.Act(ctx, s, r)
	}
}

func TestIndependentStepsStartTogether(t *testing.T) {
	e := operation()
	a, c := make(chan struct{}), make(chan struct{})
	e.Drivers["a"] = &rendezvous{fixture{state: "absent"}, a, c}
	e.Drivers["c"] = &rendezvous{fixture{state: "absent"}, c, a}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := e.Execute(ctx, e.Preview(ctx, true)); err != nil {
		t.Fatal(err)
	}
	if e.State.Records["b"].Outcome != "done" {
		t.Fatal("dependent step not scheduled")
	}
}

func TestReplanPreservesUnresolvedDependencies(t *testing.T) {
	ctx := t.Context()
	e := operation()
	e.Drivers["a"].(*fixture).loseReply = false
	e.Drivers["b"].(*fixture).loseReply = true
	if err := e.Execute(ctx, e.Preview(ctx, true)); err == nil {
		t.Fatal("expected interruption")
	}
	first := e.Operation
	next := operation().Operation
	next.ReplannedFrom = first.ID
	next.ID = "second"
	next.Commit = "new"
	next.Plan.Steps[0].Request = "changed"
	e.Operation = next
	if len(e.State.Compare(next).Protected) != 1 {
		t.Fatal("missed prerequisite change")
	}
	if err := e.Execute(ctx, e.Preview(ctx, true)); err == nil || e.State.Last != first {
		t.Fatal("replaced unresolved plan")
	}
	next.Plan.Steps[0].Request = "1"
	next.Plan.Steps[2].Request = "allowed"
	if len(e.State.Compare(next).Protected) != 0 {
		t.Fatal("unrelated step was protected")
	}
	next.Plan.Steps[2].Request = "3"
	continuation := *first
	continuation.ContinuedFrom = first.ID
	continuation.ID = "next"
	e.Operation = &continuation
	e.Drivers["b"].(*fixture).state = "present"
	if err := e.Execute(ctx, e.Preview(ctx, true)); err != nil {
		t.Fatal(err)
	}
	if e.State.Last.PlanID() != first.ID || e.State.Last.ID == first.ID || e.Drivers["b"].(*fixture).calls != 1 {
		t.Fatal("repeated unknown effect or changed plan id")
	}
}

func TestContinuationLocksToolBytes(t *testing.T) {
	old := Operation{Command: "apply", ID: "first", Tools: map[string]ToolPin{"helm": {Version: "4.2.2", SHA256: "old"}}}
	state := State{Last: &old}
	next := old
	next.ID = "retry"
	next.ContinuedFrom = old.ID
	if err := state.checkPlan(&next); err != nil {
		t.Fatal(err)
	}
	next.Tools = map[string]ToolPin{"helm": {Version: "4.2.2", SHA256: "new"}}
	if state.checkPlan(&next) == nil {
		t.Fatal("tool substitution on continuation")
	}
}

func TestImmutableChangesBlockBeforeObservation(t *testing.T) {
	e := operation()
	e.State.Records = map[string]Record{"b": {Request: "old", Immutable: "external"}}
	e.Operation.Plan.Steps[1].Immutable = "managed"
	for _, observe := range []bool{true, false} {
		decisions := e.Preview(t.Context(), observe)
		if decisions[1].Decision != "blocked" || decisions[1].Reason != "apply.immutable-field-changed" {
			t.Fatal(decisions)
		}
		if e.Execute(t.Context(), decisions) == nil || e.Drivers["a"].(*fixture).calls != 0 {
			t.Fatal("acted before immutable check")
		}
	}
}

type dependent struct {
	*fixture
	parent *fixture
}

func (d dependent) Observe(ctx context.Context, s plan.Step, r Record) (Observation, error) {
	if d.parent.state != "present" {
		return Observation{}, AwaitingInput
	}
	return d.fixture.Observe(ctx, s, r)
}
func TestPredecessorSuppliesInput(t *testing.T) {
	for _, state := range []string{"foreign", "unknown", "absent"} {
		e := operation()
		parent := e.Drivers["a"].(*fixture)
		parent.loseReply = false
		child := &fixture{state: state}
		e.Drivers["b"] = dependent{child, parent}
		preview := e.Preview(t.Context(), true)
		if preview[1].Decision != "prepare" {
			t.Fatal(preview)
		}
		err := e.Execute(t.Context(), preview)
		if (err == nil) != (state == "absent") || child.calls > 0 && state != "absent" {
			t.Fatal(state, err)
		}
	}
}

type remedied struct{ *fixture }

func (remedied) Observe(context.Context, plan.Step, Record) (Observation, error) {
	return Observation{Note: "fix the input"}, Remedy{Err: errors.New("unknown observation"), Next: "change it, then run apply"}
}

// Proves: PLAN-20, OS-61.
func TestRefusedObservationKeepsItsRemedy(t *testing.T) {
	e := operation()
	e.Drivers["a"] = remedied{e.Drivers["a"].(*fixture)}
	d := e.Preview(t.Context(), true)[0]
	if d.Decision != "blocked" || d.Reason != "safety.unknown-state" || d.Note != "fix the input" || d.Next != "change it, then run apply" {
		t.Fatal(d)
	}
}

func TestInitialFieldsAfterCreation(t *testing.T) {
	e := operation()
	first := e.Drivers["a"].(*fixture)
	first.loseReply = false
	e.Operation.Plan.Steps[0].Initial = "before"
	ctx := t.Context()
	if err := e.Execute(ctx, e.Preview(ctx, true)); err != nil {
		t.Fatal(err)
	}
	e.Operation.Plan.Steps[0].Initial = "after"
	for _, live := range []bool{false, true} {
		choice := e.Preview(ctx, live)[0]
		if choice.Decision != "unchanged" || !strings.Contains(choice.Note, "apply.initial-field-changed") {
			t.Fatal(choice)
		}
	}
	if err := e.Execute(ctx, e.Preview(ctx, true)); err != nil {
		t.Fatal(err)
	}
	r := e.State.Records["a"]
	if first.calls != 1 || r.Initial != "before" {
		t.Fatal("changed an existing allocation")
	}
	r.Outcome = "unknown"
	e.State.Records["a"] = r
	if choice := e.Preview(ctx, true)[0]; choice.Decision != "blocked" || choice.Reason != "apply.pending-object" {
		t.Fatal(choice)
	}
}

type recovering struct {
	fixture
	mode string
}

func (r *recovering) Observe(context.Context, plan.Step, Record) (Observation, error) {
	return Observation{State: "partial", RetrySafe: true, Stopped: true, Pin: "same", Continuation: r.mode}, nil
}
func TestRetryRequiresSameScope(t *testing.T) {
	e := operation()
	e.State.Records = map[string]Record{"a": {Outcome: "unknown", Attempt: 1, Creator: "prior", Request: "1"}}
	d := &recovering{mode: "wait"}
	e.Drivers["a"] = d
	decisions := e.Preview(t.Context(), true)
	if decisions[0].Decision != "create" || decisions[0].Continuation != "wait" {
		t.Fatal(decisions)
	}
	d.mode = "continue"
	if e.Execute(t.Context(), decisions) == nil || d.calls != 0 {
		t.Fatal("allowed wider scope")
	}
}

type stagedFixture struct {
	fixture
	waiting bool
}

func (f *stagedFixture) Observe(ctx context.Context, s plan.Step, r Record) (Observation, error) {
	if f.waiting {
		return Observation{}, AwaitingInput
	}
	o, err := f.fixture.Observe(ctx, s, r)
	o.Refresh = true
	return o, err
}
func TestDeferredStageIsReadOnly(t *testing.T) {
	for _, state := range []string{"absent", "present"} {
		e := operation()
		e.Drivers["a"] = &fixture{state: "present"}
		e.Operation.Plan.Steps[1].Action = "adopt"
		f := &stagedFixture{fixture: fixture{state: state}, waiting: true}
		e.Drivers["b"] = f
		e.State.Records = map[string]Record{"a": {Outcome: "done", Identity: "a", Request: "1"}, "b": {Outcome: "done", Identity: "b", Request: "old"}}
		preview := e.Preview(t.Context(), true)
		if preview[1].Decision != "prepare" {
			t.Fatal(preview)
		}
		f.waiting = false
		err := e.Execute(t.Context(), preview)
		if (err == nil) != (state == "present") || f.calls != 0 {
			t.Fatal(state, err, f.calls)
		}
	}
}

// Proves: PACKAGES-55
func TestPlacementWaitsForRefreshedOutputs(t *testing.T) {
	for _, drift := range []bool{false, true} {
		e := operation()
		e.Drivers["a"] = &fixture{state: "present"}
		e.Operation.Plan.Steps[1].Action = "placeSecrets"
		f := &stagedFixture{fixture: fixture{state: "present"}, waiting: true}
		e.Drivers["b"] = f
		e.State.Records = map[string]Record{"a": {Outcome: "done", Identity: "a", Request: "1"}, "b": {Outcome: "done", Identity: "b", Request: "2"}}
		preview := e.Preview(t.Context(), true)
		if preview[1].Decision != "prepare" {
			t.Fatal(preview)
		}
		f.waiting = false
		if drift {
			e.Drivers["b"] = &driftFixture{}
		}
		err := e.Execute(t.Context(), preview)
		if (err == nil) == drift || f.calls != 0 {
			t.Fatal(drift, err, f.calls)
		}
	}
}

type driftFixture struct{ fixture }

func (f *driftFixture) Observe(_ context.Context, s plan.Step, _ Record) (Observation, error) {
	return Observation{Identity: s.ID, State: "present", LiveDrift: true}, nil
}
func TestUnsupportedUpdateStopsBeforeFirstEffect(t *testing.T) {
	run := operation()
	s := &run.Operation.Plan.Steps[1]
	s.Object, s.Action = "Machine/server", "provision"
	run.State.Records = map[string]Record{s.ID: {Outcome: "done", Identity: s.ID, Request: s.Request}}
	run.Drivers[s.ID] = &driftFixture{}
	before := run.Preview(t.Context(), true)
	if before[1].Decision != "blocked" || run.Execute(t.Context(), before) == nil || run.Drivers["a"].(*fixture).calls != 0 {
		t.Fatal(before)
	}
}

// Proves: PLAN-70, PLAN-S22
// A live change of a CephPool blocks with its own code
// and leaves the pool and its record alone.
func TestCephPoolLiveChangeIsUpdateUnsupported(t *testing.T) {
	run := operation()
	s := &run.Operation.Plan.Steps[1]
	s.Object, s.Action = "CephPool/rbd", "configure"
	done := Record{Outcome: "done", Identity: s.ID, Request: s.Request}
	run.State.Records = map[string]Record{s.ID: done}
	pool := &driftFixture{}
	run.Drivers[s.ID] = pool
	preview := run.Preview(t.Context(), true)
	if preview[1].Decision != "blocked" || preview[1].Reason != "apply.update-unsupported" || !strings.Contains(preview[1].Note, "CephPool") {
		t.Fatal(preview)
	}
	if run.Execute(t.Context(), preview) == nil || pool.calls != 0 || !reflect.DeepEqual(run.State.Records[s.ID], done) {
		t.Fatal("changed a pool without an update path")
	}
}
