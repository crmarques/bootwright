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

var errStillRuns = errors.New("safety.unknown-state: the recorded worker may still run")

func stopIf(ok bool) error {
	if ok {
		return nil
	}
	return errStillRuns
}

func unfinishedApply(t *testing.T, stopped func(plan.Step, Record) error, machine Driver) (Execution, *State) {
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
	_, state := unfinishedApply(t, func(plan.Step, Record) error { return stopIf(stopped) }, machine)
	if rec := state.Records["Machine/a"]; rec.Outcome != "unknown" || !rec.StopRequired {
		t.Fatal(rec)
	}
	machine.state = "absent"
	destroy := removal(state, "destroy", "machine", "apply", plan.Step{ID: "Machine/a", Object: "Machine/a", Action: "destroy", Request: "a"})
	destroy.Drivers["Machine/a"] = machine
	destroy.CheckStopped = func(plan.Step, Record) error { return stopIf(stopped) }
	if _, err := destroy.Preview(ctx); err == nil || !errors.Is(err, errStillRuns) || !strings.Contains(err.Error(), "safety.unknown-state") {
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

// The commands an unfinished machine discover advises all run: the same
// discover resumes it, and an apply or a destroy takes it over when its plan
// covers every unresolved record. A failed inventory boot proved its worker
// stopped and needs no owner; a boot of unknown outcome keeps blocking.
//
// Proves: MACHINES-58, APPLY-7, DESTROY-55
func TestAnApplyOrADestroySupersedesAnUnfinishedDiscover(t *testing.T) {
	discover := &Operation{ID: "discover", Command: "discover", Scope: "node", Plan: &plan.Plan{Steps: []plan.Step{
		{ID: "ArtifactServer/a", Object: "ArtifactServer/a", Request: "a"},
		{ID: "Machine/node/inventory", Object: "Machine/node", Action: "inventory", Request: "i", Needs: []string{"ArtifactServer/a"}},
	}}}
	state := &State{Last: discover, Records: map[string]Record{
		"ArtifactServer/a":       {Object: "ArtifactServer/a", Request: "a", Creator: "discover", Outcome: "done"},
		"Machine/node/inventory": {Object: "Machine/node", Action: "inventory", Request: "i", Creator: "discover", Outcome: "failed"},
	}}
	if old, err := state.PendingPlan("discover", "node", ""); err != nil || old != discover {
		t.Fatal("the same discover must resume", old, err)
	}
	server := plan.Step{ID: "ArtifactServer/a", Object: "ArtifactServer/a", Request: "a"}
	for _, command := range []string{"apply", "destroy"} {
		if state.Supersedable(command, "server") != discover {
			t.Fatal(command, "must supersede an unfinished discover")
		}
		next := &Operation{ID: command, Command: command, Scope: "server", Supersedes: "discover", Plan: &plan.Plan{Steps: []plan.Step{server}}}
		if err := state.checkPlan(next); err != nil {
			t.Fatal(command, err)
		}
	}
	if state.Supersedable("diff", "server") != nil {
		t.Fatal("only apply, destroy and forget take over an operation")
	}
	unknown := state.Records["Machine/node/inventory"]
	unknown.Outcome, unknown.StopRequired = "unknown", true
	state.Records["Machine/node/inventory"] = unknown
	next := &Operation{ID: "apply", Command: "apply", Scope: "server", Supersedes: "discover", Plan: &plan.Plan{Steps: []plan.Step{server}}}
	if err := state.Supersede(next); err == nil || !strings.Contains(err.Error(), "Machine/node/inventory") {
		t.Fatal("an inventory boot of unknown outcome must keep an owner", err)
	}
	state.Last = &Operation{ID: "apply-1", Command: "apply", Scope: "all"}
	if state.Supersedable("apply", "server") != nil {
		t.Fatal("an apply never supersedes another apply")
	}
}

// Proves: DESTROY-55, DESTROY-58
func TestSupersedeNamesTheObjectsOfMissedRecords(t *testing.T) {
	state := &State{Last: &Operation{ID: "apply", Command: "apply", Scope: "all"}, Records: map[string]Record{
		"Machine/node":           {Object: "Machine/node", Action: "provision", Outcome: "failed"},
		"Machine/node/inventory": {Object: "Machine/node", Action: "inventory", Outcome: "unknown"},
		"OpenShiftCluster/ocp-a": {Object: "OpenShiftCluster/ocp-a", Action: "install", Outcome: "failed"},
		"NTPServer/time":         {Object: "NTPServer/time", Action: "provision", Outcome: "done"},
		"Machine/other":          {Object: "Machine/other", Action: "provision", Outcome: "failed"},
	}}
	next := &Operation{ID: "destroy", Command: "destroy", Scope: "other", Supersedes: "apply", Plan: &plan.Plan{Steps: []plan.Step{{ID: "Machine/other", Object: "Machine/other"}}}}
	var missed *Uncovered
	if err := state.Supersede(next); !errors.As(err, &missed) || !strings.HasPrefix(err.Error(), "apply.replan-required: ") || missed.Operation != "apply" ||
		strings.Join(missed.Steps, " ") != "Machine/node Machine/node/inventory OpenShiftCluster/ocp-a" || strings.Join(missed.Objects, " ") != "Machine/node OpenShiftCluster/ocp-a" {
		t.Fatal(err, missed)
	}
	next.Plan.Steps = append(next.Plan.Steps, plan.Step{ID: "Machine/node", Object: "Machine/node"}, plan.Step{ID: "OpenShiftCluster/ocp-a", Object: "OpenShiftCluster/ocp-a", RetireWith: []string{"Machine/node/inventory"}})
	if err := state.Supersede(next); err != nil {
		t.Fatal(err)
	}
}

// destroy releases the record of a failed inventory boot, which proved its
// worker stopped and has no identity; a boot of unknown outcome still needs
// its stop proved, and a release of another record without identity stays
// refused.
//
// Proves: DESTROY-55, PLAN-73, MACHINES-58
func TestDestroyReleasesAFailedInventoryBoot(t *testing.T) {
	ctx := t.Context()
	id := "Machine/node/inventory"
	failed := Record{Object: "Machine/node", Action: "inventory", Request: "i", Creator: "discover", Outcome: "failed"}
	state := &State{Last: &Operation{ID: "discover", Command: "discover", Scope: "node"}, Records: map[string]Record{id: failed}}
	release := plan.Step{ID: id, Object: "Machine/node", Action: "release", Request: "i"}
	all := removal(state, "destroy", "all", "discover", release)
	approved, err := all.Preview(ctx)
	if err != nil || approved[0].Decision != "release" {
		t.Fatal("destroy must release a failed inventory record", approved, err)
	}
	if err = all.Execute(ctx, approved); err != nil || len(state.Records) != 0 || state.Last.Supersedes != "discover" {
		t.Fatal(err, state.Records)
	}
	unknown := failed
	unknown.Outcome, unknown.StopRequired = "unknown", true
	lost := removal(&State{Last: &Operation{ID: "discover", Command: "discover"}, Records: map[string]Record{id: unknown}}, "destroy", "all", "discover", release)
	lost.CheckStopped = func(plan.Step, Record) error { return nil }
	if _, err = lost.Preview(ctx); err == nil || !strings.Contains(err.Error(), "safety.unknown-state") {
		t.Fatal("released an inventory boot of unknown outcome", err)
	}
	other := failed
	other.Action = "provision"
	claim := removal(&State{Last: &Operation{ID: "discover", Command: "discover"}, Records: map[string]Record{id: other}}, "destroy", "all", "discover", release)
	if _, err = claim.Preview(ctx); err == nil || !strings.Contains(err.Error(), "safety.unknown-state") {
		t.Fatal("released a failed attempt of another step without identity", err)
	}
}
