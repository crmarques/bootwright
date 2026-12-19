package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/plan"
)

type disappearing struct {
	fixture
	attempts int
}

func (d *disappearing) Remove(_ context.Context, _ plan.Step, r Record) error {
	d.attempts++
	d.state = "unknown"
	return errors.New("lost reply")
}

// Proves: DESTROY-59
func TestRemovalInputDropsTheWaitWhereverItIsWrapped(t *testing.T) {
	s := plan.Step{ID: "OpenShiftCluster/c2", Object: "OpenShiftCluster/c2"}
	for _, c := range []struct {
		err  error
		need string
	}{
		{fmt.Errorf("%w: the inventory of Machine/m1 expired", AwaitingInput), "the inventory of Machine/m1 expired"},
		{fmt.Errorf("%s: %w: the inventory of Machine/m1 expired", s.ID, AwaitingInput), s.ID + ": the inventory of Machine/m1 expired"},
		{fmt.Errorf("Machine/m1: %w", AwaitingInput), "Machine/m1"},
		{AwaitingInput, AwaitingInput.Error()},
	} {
		got := RemovalInput(s, c.err).Error()
		want := "destroy.input-unavailable: a removal uses only recorded evidence and runs no planned step, and this one still asked for an input: " + c.need
		if got != want {
			t.Fatalf("%v: %q", c.err, got)
		}
	}
}

// Proves: OUTPUT-32.
func TestRetirementResumesByObservation(t *testing.T) {
	ctx := t.Context()
	d := &disappearing{fixture: fixture{state: "present"}}
	step := plan.Step{ID: "machine", Action: "destroy", Request: "initial", RetireWith: []string{"child"}}
	state := &State{Records: map[string]Record{step.ID: {Object: step.ID, Request: step.Request, Creator: "apply", Identity: step.ID, Outcome: "done"}}}
	state.Records["child"] = Record{Object: "child", Creator: "apply", Identity: "resource", Outcome: "done"}
	op := &Operation{ID: "first", Command: "destroy", Plan: &plan.Plan{Steps: []plan.Step{step}}}
	r := Retirement{Operation: op, State: state, Drivers: map[string]Driver{step.ID: d}, Save: func(*State) error { return nil }}
	var results []bool
	r.Track = func(ctx context.Context, i int, id string, checking bool) (context.Context, func(bool)) {
		if i != 0 || id != step.ID {
			t.Fatal(i, id)
		}
		return ctx, func(ok bool) {
			if !checking {
				results = append(results, ok)
			}
		}
	}
	stopped := false
	r.CheckStopped = func(_ plan.Step, rec Record) error {
		return stopIf(stopped && rec.RetirementAttempt == 1 && rec.Operation == "first")
	}
	approved, err := r.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(ctx, approved); err == nil || d.attempts != 1 || state.Records[step.ID].Outcome != "retiring" || state.Records["child"].Outcome != "done" {
		t.Fatal("lost unverified removal", err)
	}
	if _, err = r.Preview(ctx); err == nil {
		t.Fatal("retried unknown removal")
	}
	d.state = "absent"
	if _, err = r.Preview(ctx); err == nil {
		t.Fatal("absence alone released live worker")
	}
	stopped = true
	next := *op
	next.ID, next.ContinuedFrom = "second", op.ID
	r.Operation = &next
	approved, err = r.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(ctx, approved); err != nil || d.attempts != 1 || len(state.Records) > 0 || state.Retired[step.ID][0].Identity != step.ID || len(state.Retired["child"]) != 1 || state.Retired["child"][0].RetirementID != "first" {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0] || !results[1] {
		t.Fatal("incorrect destroy progress", results)
	}
}

// Proves: DESTROY-37
func TestUnprovedAbsenceCarriesItsCode(t *testing.T) {
	ctx := t.Context()
	d := &disappearing{fixture: fixture{state: "present"}}
	step := plan.Step{ID: "machine", Action: "destroy", Request: "initial"}
	state := &State{Records: map[string]Record{step.ID: {Object: step.ID, Request: step.Request, Creator: "apply", Identity: step.ID, Outcome: "done"}}}
	op := &Operation{ID: "first", Command: "destroy", Plan: &plan.Plan{Steps: []plan.Step{step}}}
	r := Retirement{Operation: op, State: state, Drivers: map[string]Driver{step.ID: d}, Save: func(*State) error { return nil }}
	approved, err := r.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = r.Execute(ctx, approved)
	if !errors.Is(err, diagnostics.ErrAbsenceNotProved) || err.Error() != "destroy.absence-not-proved\nsafety.unknown-state\nlost reply" {
		t.Fatalf("%q", err)
	}
}

func firstCode(err error) string {
	if code, ok := diagnostics.Carried(err); ok {
		return code
	}
	switch e := err.(type) {
	case interface{ Unwrap() error }:
		return firstCode(e.Unwrap())
	case interface{ Unwrap() []error }:
		for _, member := range e.Unwrap() {
			if code := firstCode(member); code != "" {
				return code
			}
		}
	}
	return ""
}

type unverifiedPlay struct{}

func (unverifiedPlay) Error() string       { return "playbook did not return verified evidence" }
func (unverifiedPlay) ActionCause() string { return "playbook did not return verified evidence" }

type failingRetirement struct {
	fixture
	err error
}

func (d *failingRetirement) Observe(context.Context, plan.Step, Record) (Observation, error) {
	return Observation{}, d.err
}

func (d *failingRetirement) Remove(context.Context, plan.Step, Record) error { return nil }

// Proves: ARCHITECTURE-20, OUTPUT-36
func TestRetirementObservationPlayIsUnknown(t *testing.T) {
	step := plan.Step{ID: "machine", Action: "destroy", Request: "initial"}
	for _, test := range []struct {
		err  error
		code string
	}{
		{unverifiedPlay{}, "safety.unknown-state"},
		{errors.Join(unverifiedPlay{}, diagnostics.ErrForeign), "safety.foreign"},
		{errors.Join(unverifiedPlay{}, diagnostics.ErrDNS), "safety.unknown-state"},
	} {
		state := &State{Records: map[string]Record{step.ID: {Object: step.ID, Request: step.Request, Creator: "apply", Identity: step.ID, Outcome: "done"}}}
		op := &Operation{ID: "first", Command: "destroy", Plan: &plan.Plan{Steps: []plan.Step{step}}}
		r := Retirement{Operation: op, State: state, Drivers: map[string]Driver{step.ID: &failingRetirement{err: test.err}}, Save: func(*State) error { return nil }}
		_, err := r.Preview(t.Context())
		if got := firstCode(err); got != test.code || !strings.Contains(err.Error(), "playbook did not return verified evidence") {
			t.Fatalf("%v: %q %v", test.err, got, err)
		}
	}
	if diagnostics.Typed(errors.New("safety.unknown-state")) || diagnostics.Typed(nil) {
		t.Fatal("text is no typed code")
	}
}

func TestForgetIsNotProofOfAbsence(t *testing.T) {
	ctx := t.Context()
	step := plan.Step{ID: "machine", Action: "forget", Request: "initial"}
	state := &State{Records: map[string]Record{step.ID: {Object: step.ID, Request: step.Request, Outcome: "unknown"}}}
	op := &Operation{ID: "forget", Command: "forget", Plan: &plan.Plan{Steps: []plan.Step{step}}}
	run := Retirement{Operation: op, State: state, Save: func(*State) error { return nil }}
	preview, err := run.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Execute(ctx, preview); err != nil {
		t.Fatal(err)
	}
	apply := Execution{State: state, Operation: op, Drivers: map[string]Driver{step.ID: &fixture{state: "absent"}}}
	if d := apply.Preview(ctx, true)[0]; d.Decision != "blocked" {
		t.Fatal(d)
	}
}

func TestBlockedPreviewStopsIndependentEffects(t *testing.T) {
	run := operation()
	run.Drivers["a"].(*fixture).state = "foreign"
	if err := run.Execute(t.Context(), run.Preview(t.Context(), true)); err == nil || run.Drivers["c"].(*fixture).calls != 0 {
		t.Fatal("acted on a blocked preview")
	}
}

func TestRetirementReplanProtectsTransitivePrerequisites(t *testing.T) {
	old := &Operation{ID: "original", Command: "destroy", Plan: &plan.Plan{Steps: []plan.Step{
		{ID: "workload", Needs: []string{"cluster"}},
		{ID: "cluster", Needs: []string{"machine"}},
		{ID: "machine", Request: "a"},
	}}}
	state := State{Last: old, Records: map[string]Record{"workload": {Outcome: "retiring"}, "machine": {Outcome: "done"}}}
	next := &Operation{ID: "replacement", Command: "destroy", ReplannedFrom: old.ID, Plan: &plan.Plan{Steps: append([]plan.Step(nil), old.Plan.Steps...)}}
	if err := state.checkPlan(next); err != nil {
		t.Fatal(err)
	}
	next.Plan.Steps[2].Request = "other"
	if err := state.checkPlan(next); err == nil {
		t.Fatal("retirement replan changed an indirect prerequisite")
	}
}

func TestDetachedRunRemainsIsolated(t *testing.T) {
	ctx := t.Context()
	step := plan.Step{ID: "addon", Action: "detach", Request: "request", Binding: &api.BindingPlan{}}
	d := &disappearing{fixture: fixture{state: "present"}}
	state := &State{Records: map[string]Record{step.ID: {Request: step.Request, Outcome: "done", Identity: step.ID, Attempt: 2}}}
	op := &Operation{ID: "retire", Command: "destroy", Plan: &plan.Plan{Steps: []plan.Step{step}}}
	r := Retirement{State: state, Operation: op, Drivers: map[string]Driver{step.ID: d}, Save: func(*State) error { return nil }}
	if _, err := r.Preview(ctx); err == nil {
		t.Fatal("unverified receiver")
	}
	r.Receivers = map[string]string{step.ID: "operator"}
	approved, err := r.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(ctx, approved); err != nil {
		t.Fatal(err)
	}
	rec := state.Retired[step.ID][0]
	if rec.Disposition != "detach" || rec.Receiver != "operator" || rec.Outcome != "detached" || rec.Attempt != 2 || d.attempts != 0 {
		t.Fatal(rec)
	}
	e := Execution{State: state, Operation: op, Drivers: r.Drivers}
	if e.Preview(ctx, true)[0].Reason != "safety.isolation-required" {
		t.Fatal("automatic adoption")
	}
}

type interruptedWithdrawal struct {
	disappearing
	commit string
	calls  int
}

func (d *interruptedWithdrawal) Withdrawal() string { return d.commit }
func (d *interruptedWithdrawal) Detach(_ context.Context, _ plan.Step, r Record) error {
	if r.Withdrawal != "reviewed" || r.Attempt != 3 || r.Outcome != "retiring" {
		return errors.New("lost retirement intent")
	}
	d.calls++
	if d.calls == 1 {
		return errors.New("interrupted after Git accepted withdrawal")
	}
	return nil
}

func TestResumeReviewedWithdrawal(t *testing.T) {
	ctx := t.Context()
	d := &interruptedWithdrawal{commit: "reviewed"}
	d.state = "present"
	s := plan.Step{ID: "child", Action: "detach", Request: "recipe", Binding: &api.BindingPlan{}}
	state := &State{Records: map[string]Record{s.ID: {Request: s.Request, Outcome: "done", Identity: s.ID, Attempt: 3}}}
	run := Retirement{State: state, Drivers: map[string]Driver{s.ID: d}, Receivers: map[string]string{s.ID: "operator"}, Save: func(*State) error { return nil }}
	attempt := func(id string) error {
		op := &Operation{ID: id, Command: "destroy", Plan: &plan.Plan{Steps: []plan.Step{s}}}
		if state.Last != nil {
			op.ContinuedFrom = state.Last.PlanID()
		}
		run.Operation = op
		decisions, err := run.Preview(ctx)
		if err != nil {
			return err
		}
		return run.Execute(ctx, decisions)
	}
	if attempt("initial") == nil || d.calls != 1 || state.Records[s.ID].Withdrawal != "reviewed" {
		t.Fatal("intent lost")
	}
	d.commit = "other"
	if attempt("substitution") == nil || d.calls != 1 {
		t.Fatal("changed target accepted")
	}
	d.commit = "reviewed"
	if err := attempt("retry"); err != nil || d.calls != 2 || state.Retired[s.ID][0].Attempt != 3 {
		t.Fatal(err)
	}
}

// Proves: DESTROY-55
func TestDoneRecordWithoutIdentityIsRefused(t *testing.T) {
	step := plan.Step{ID: "cluster", Object: "cluster", Action: "destroy", Request: "initial"}
	state := &State{Records: map[string]Record{step.ID: {Object: step.ID, Request: step.Request, Creator: "apply", Outcome: "done"}}}
	r := Retirement{Operation: &Operation{ID: "first", Plan: &plan.Plan{Steps: []plan.Step{step}}}, State: state, Drivers: map[string]Driver{step.ID: &disappearing{fixture: fixture{state: "present"}}}}
	if _, err := r.Preview(t.Context()); err == nil {
		t.Fatal("accepted a done record without identity")
	}
}

type vanishing struct{ fixture }

func (d *vanishing) Remove(context.Context, plan.Step, Record) error {
	d.state = "absent"
	return nil
}

// Proves: DESTROY-60, DESTROY-37, DESTROY-S16
func TestRunStepsRetireWithTheirTarget(t *testing.T) {
	ctx := t.Context()
	cluster := plan.Step{ID: "OpenShiftCluster/ocp-a", Object: "OpenShiftCluster/ocp-a", Action: "destroy", Request: "install", RetireWith: []string{"AddonBinding/lb on OpenShiftCluster/ocp-a/pool"}}
	binding := &api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: "lb", TargetKind: api.OpenShiftCluster, TargetName: "ocp-a"}}
	recipe := plan.Step{ID: cluster.RetireWith[0], Object: "AddonBinding/lb", Action: "reconcile", Request: "pool", Binding: binding, Target: cluster.Object}
	run := Record{Object: recipe.Object, Action: recipe.Action, Request: recipe.Request, Creator: "apply", Identity: recipe.ID, Outcome: "done", Recipe: &recipe}
	retire := func(member Record, stopped bool) (*State, error) {
		state := &State{Records: map[string]Record{
			cluster.ID: {Object: cluster.Object, Request: cluster.Request, Creator: "apply", Identity: cluster.ID, Outcome: "done"},
			recipe.ID:  member,
		}}
		r := Retirement{Operation: &Operation{ID: "all", Command: "destroy", Plan: &plan.Plan{Steps: []plan.Step{cluster}}}, State: state, Drivers: map[string]Driver{cluster.ID: &vanishing{fixture{state: "present"}}}, Save: func(*State) error { return nil }}
		r.CheckStopped = func(s plan.Step, rec Record) error {
			if s.ID != recipe.ID {
				t.Fatal("checked the stop of another step", s.ID)
			}
			return stopIf(stopped)
		}
		approved, err := r.Preview(ctx)
		if err != nil {
			return state, err
		}
		return state, r.Execute(ctx, approved)
	}
	other, retiring, running := run, run, run
	other.Recipe = &plan.Step{ID: recipe.ID, Binding: binding, Target: "OpenShiftCluster/ocp-b"}
	retiring.Outcome = "retiring"
	running.StopRequired = true
	for name, member := range map[string]Record{"another target": other, "an unfinished disposition": retiring} {
		if _, err := retire(member, true); err == nil || !strings.HasPrefix(err.Error(), "OpenShiftCluster/ocp-a: destroy.in-use") {
			t.Fatal("grouped a run step of "+name, err)
		}
	}
	if _, err := retire(running, false); !errors.Is(err, errStillRuns) {
		t.Fatal("a run step's live worker did not block its target", err)
	}
	state, err := retire(running, true)
	if err != nil || len(state.Records) != 0 {
		t.Fatal(err, state.Records)
	}
	if rec := state.Retired[recipe.ID][0]; rec.Outcome != "removed" || rec.Disposition != "" || rec.Operation != "all" {
		t.Fatal("the run step did not retire with its target as teardown", rec)
	}
	e := Execution{State: state, Operation: &Operation{ID: "rebuild", Plan: &plan.Plan{Steps: []plan.Step{recipe}}}, Drivers: map[string]Driver{recipe.ID: &fixture{state: "absent"}}}
	if reason := e.Preview(ctx, true)[0].Reason; reason == "safety.isolation-required" {
		t.Fatal("a teardown excluded the run from the rebuild")
	}
}

// Proves: MACHINES-68
func TestAllocationRetiresWithItsMachine(t *testing.T) {
	ctx := t.Context()
	step := plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "destroy", Request: "install", RetireWith: []string{"Machine/guest/allocate"}}
	for _, owner := range []string{"Machine/guest", "Machine/other"} {
		d := &vanishing{fixture{state: "present"}}
		state := &State{Records: map[string]Record{
			step.ID:                  {Object: step.Object, Request: step.Request, Creator: "apply", Identity: step.ID, Outcome: "done"},
			"Machine/guest/allocate": {Object: owner, Request: "allocate", Creator: "apply", Identity: "vm", Outcome: "done"},
		}}
		r := Retirement{Operation: &Operation{ID: "gone", Command: "destroy", Plan: &plan.Plan{Steps: []plan.Step{step}}}, State: state, Drivers: map[string]Driver{step.ID: d}, Save: func(*State) error { return nil }}
		approved, err := r.Preview(ctx)
		if owner != step.Object {
			if err == nil {
				t.Fatal("grouped a record of another object")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Execute(ctx, approved); err != nil || len(state.Records) != 0 || state.Retired["Machine/guest/allocate"][0].Outcome != "removed" || state.Retired[step.ID][0].Outcome != "removed" {
			t.Fatal("allocation outlived its machine", err, state.Records)
		}
	}
}
