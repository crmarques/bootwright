package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/plan"
)

type refusing struct{ disappearing }

func (r *refusing) Act(context.Context, plan.Step, Record) error {
	r.calls++
	return errors.New("installer refused the host")
}

func unfinishedApply(t *testing.T, stopped func(plan.Step, Record) bool, machine Driver) (Execution, *State) {
	t.Helper()
	p := &plan.Plan{Steps: []plan.Step{
		{ID: "Machine/a", Object: "Machine/a", Request: "a"},
		{ID: "NTPServer/b", Object: "NTPServer/b", Request: "b"},
		{ID: "Machine/c", Object: "Machine/c", Request: "c", Needs: []string{"Machine/a"}},
	}}
	state := &State{}
	e := Execution{State: state, CheckStopped: stopped, Operation: &Operation{ID: "apply", Command: "apply", Scope: "all", Commit: "base", Plan: p}, Drivers: map[string]Driver{
		"Machine/a": machine, "NTPServer/b": &fixture{state: "absent"}, "Machine/c": &fixture{state: "absent"},
	}, Save: func(*State) error { return nil }}
	if e.Execute(t.Context(), e.Preview(t.Context(), true)) == nil || state.Last != e.Operation || state.Last.Complete {
		t.Fatal("apply completed")
	}
	return e, state
}

func removal(state *State, command, scope string, supersedes string, steps ...plan.Step) Retirement {
	op := &Operation{ID: command + "-" + scope, Command: command, Scope: scope, Supersedes: supersedes, Plan: &plan.Plan{Steps: steps}}
	return Retirement{State: state, Operation: op, Drivers: map[string]Driver{}, Save: func(*State) error { return nil }}
}

// Proves: DESTROY-55, APPLY-7
func TestRemovalSupersedesFailedApply(t *testing.T) {
	ctx := t.Context()
	machine := &refusing{disappearing{fixture: fixture{state: "absent"}}}
	apply, state := unfinishedApply(t, nil, machine)
	if rec := state.Records["Machine/a"]; rec.Outcome != "failed" || rec.Identity != "" || rec.Creator != "apply" {
		t.Fatal(rec)
	}
	narrow := removal(state, "destroy", "ntp", "apply", plan.Step{ID: "NTPServer/b", Object: "NTPServer/b", Action: "destroy", Request: "b"})
	if err := state.Supersede(narrow.Operation); err == nil || !strings.Contains(err.Error(), "apply.replan-required") || !strings.Contains(err.Error(), "Machine/a") {
		t.Fatal("left a partial attempt without an owner", err)
	}
	stale := removal(state, "forget", "machine", "other", plan.Step{ID: "Machine/a", Object: "Machine/a", Action: "forget", Request: "a"})
	if err := state.Supersede(stale.Operation); err == nil {
		t.Fatal("superseded an operation that is not the unfinished one")
	}
	forget := removal(state, "forget", "machine", "apply", plan.Step{ID: "Machine/a", Object: "Machine/a", Action: "forget", Request: "a"})
	approved, err := forget.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = forget.Execute(ctx, approved); err != nil {
		t.Fatal(err)
	}
	if state.Last != forget.Operation || !state.Last.Complete || state.Retired["Machine/a"][0].Outcome != "forgotten" || machine.attempts != 0 {
		t.Fatal("forget did not close the failed apply", state.Last)
	}
	resume := *apply.Operation
	resume.ID, resume.ContinuedFrom = "resume", apply.Operation.ID
	if err = state.checkPlan(&resume); err == nil {
		t.Fatal("resumed a superseded apply")
	}
}

// Proves: DESTROY-55, DESTROY-37
func TestDestroyAllRemovesFailedAttempt(t *testing.T) {
	ctx := t.Context()
	machine := &refusing{disappearing{fixture: fixture{state: "absent"}}}
	_, state := unfinishedApply(t, nil, machine)
	all := removal(state, "destroy", "all", "apply",
		plan.Step{ID: "NTPServer/b", Object: "NTPServer/b", Action: "destroy", Request: "b"},
		plan.Step{ID: "Machine/a", Object: "Machine/a", Action: "destroy", Request: "a"})
	all.Drivers["Machine/a"] = machine
	all.Drivers["NTPServer/b"] = &disappearing{fixture: fixture{state: "absent"}}
	approved, err := all.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if approved[1].Decision != "absent" {
		t.Fatal(approved)
	}
	if err = all.Execute(ctx, approved); err != nil || len(state.Records) != 0 || state.Retired["Machine/a"][0].Outcome != "removed" || state.Last.Supersedes != "apply" {
		t.Fatal(err, state.Records)
	}
	lost := removal(&State{Last: &Operation{ID: "apply", Command: "apply"}, Records: map[string]Record{"Machine/a": {Object: "Machine/a", Request: "a", Creator: "apply", Outcome: "failed"}}}, "destroy", "all", "apply", plan.Step{ID: "Machine/a", Object: "Machine/a", Action: "destroy", Request: "a"})
	lost.Drivers["Machine/a"] = &disappearing{fixture: fixture{state: "partial"}}
	if _, err = lost.Preview(ctx); err == nil || !strings.Contains(err.Error(), "safety.unknown-state") {
		t.Fatal("removed an attempt whose result is unproved", err)
	}
}

// Proves: DESTROY-55, SAFETY-39, DESTROY-40
func TestUnknownAttemptNeedsStopProofOnlyForDestroy(t *testing.T) {
	ctx := t.Context()
	stopped := false
	machine := &disappearing{fixture: fixture{state: "absent", loseReply: true}}
	_, state := unfinishedApply(t, func(plan.Step, Record) bool { return stopped }, machine)
	if rec := state.Records["Machine/a"]; rec.Outcome != "unknown" || !rec.StopRequired {
		t.Fatal(rec)
	}
	machine.state = "absent"
	destroy := removal(state, "destroy", "machine", "apply", plan.Step{ID: "Machine/a", Object: "Machine/a", Action: "destroy", Request: "a"})
	destroy.Drivers["Machine/a"] = machine
	destroy.CheckStopped = func(plan.Step, Record) bool { return stopped }
	if _, err := destroy.Preview(ctx); err == nil || !strings.Contains(err.Error(), "verify worker termination") {
		t.Fatal("destroyed an attempt whose worker may still run", err)
	}
	forget := removal(state, "forget", "machine", "apply", plan.Step{ID: "Machine/a", Object: "Machine/a", Action: "forget", Request: "a"})
	forget.CheckStopped = destroy.CheckStopped
	approved, err := forget.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = forget.Execute(ctx, approved); err != nil || state.Retired["Machine/a"][0].Outcome != "forgotten" || state.Last.Supersedes != "apply" {
		t.Fatal(err)
	}
}
