package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/crmarques/bootwright/internal/plan"
)

type failingWrite struct {
	calls  int
	proved bool
}

func (f *failingWrite) Observe(context.Context, plan.Step, Record) (Observation, error) {
	return Observation{State: "absent", Stopped: f.proved || f.calls == 0, RetrySafe: true}, nil
}

func (f *failingWrite) Act(context.Context, plan.Step, Record) error {
	f.calls++
	return errors.New("playbook failed on the remote host")
}

// Proves: PLAN-73, PLAN-15, PLAN-16, SAFETY-39, SAFETY-56
func TestFailedRemoteWriteRecordsFailedOnlyWithProof(t *testing.T) {
	ctx := t.Context()
	p := &plan.Plan{Steps: []plan.Step{{ID: "Machine/proved", Request: "a"}, {ID: "Machine/unproved", Request: "b"}}}
	proved, unproved := &failingWrite{proved: true}, &failingWrite{}
	e := Execution{State: &State{}, CheckStopped: func(plan.Step, Record) error { return errStillRuns }, Operation: &Operation{ID: "op", Commit: "base", Plan: p}, Drivers: map[string]Driver{
		"Machine/proved": proved, "Machine/unproved": unproved,
	}, Save: func(*State) error { return nil }}
	if e.Execute(ctx, e.Preview(ctx, true)) == nil {
		t.Fatal("failed attempts succeeded")
	}
	if rec := e.State.Records["Machine/proved"]; rec.Outcome != "failed" || rec.StopRequired {
		t.Fatal("proved failure not recorded failed", rec)
	}
	if rec := e.State.Records["Machine/unproved"]; rec.Outcome != "unknown" || !rec.StopRequired {
		t.Fatal("unproved failure not kept unknown", rec)
	}
	next := e.Preview(ctx, true)
	if next[0].Decision != "create" {
		t.Fatal("proved failure needs a stop proof", next[0])
	}
	if next[1].Decision != "blocked" || next[1].Reason != "safety.unknown-state" {
		t.Fatal("unproved failure retried without a stop proof", next[1])
	}
	if proved.calls != 1 || unproved.calls != 1 {
		t.Fatal("repeated effect", proved.calls, unproved.calls)
	}
}
