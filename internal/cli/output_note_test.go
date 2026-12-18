package cli

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

type goSideFailure struct{ acted bool }

func (d *goSideFailure) Observe(context.Context, plan.Step, engine.Record) (engine.Observation, error) {
	return engine.Observation{State: "absent", Stopped: !d.acted}, nil
}

func (d *goSideFailure) Act(context.Context, plan.Step, engine.Record) error {
	d.acted = true
	return errors.New("installer identity or inputs unverified")
}

// Proves: OUTPUT-38, SAFETY-63, OUTPUT-S19.
func TestAGoSideFailureEndsTheRetainedOutputAndNamesResume(t *testing.T) {
	active, err := (workspace.Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	op := "op-" + strings.Repeat("f", 32)
	step := "OpenShiftCluster/ocp-01"
	e := engine.Execution{State: &engine.State{}, Operation: &engine.Operation{ID: op, Commit: "base", Plan: &plan.Plan{Steps: []plan.Step{{ID: step, Request: "a"}}}},
		Drivers: map[string]engine.Driver{step: &goSideFailure{}}, Save: func(*engine.State) error { return nil },
		CheckStopped: func(plan.Step, engine.Record) error { return errors.New("safety.unknown-state: not stopped") }, Output: retainOutput(active, op)}
	err = e.Execute(t.Context(), e.Preview(t.Context(), true))
	var stalled *engine.CheckProgress
	if !errors.As(err, &stalled) || stalled.Cause == "" {
		t.Fatalf("the stop lost its account: %v", err)
	}
	rec := e.State.Records[step]
	data, err := os.ReadFile(active.OutputPath(rec.Output))
	if err != nil || string(data) != "# bootwright: the effect failed: installer identity or inputs unverified\n" {
		t.Fatalf("%q %v", data, err)
	}
	c := &command{}
	c.context = "lab"
	d := c.stalledCheck(*stalled, "failed")
	if d.Code != "safety.unknown-state" || d.Next != "bootwright operation resume --context lab --id "+op || d.Details["cause"] != stalled.Cause {
		t.Fatalf("%+v", d)
	}
}
