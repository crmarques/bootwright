package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type waitingRemoval struct{}

func (waitingRemoval) Observe(context.Context, plan.Step, engine.Record) (engine.Observation, error) {
	return engine.Observation{}, fmt.Errorf("%w: the RAM-only Linux inventory of Machine/m1 is missing or expired", engine.AwaitingInput)
}

func (waitingRemoval) Act(context.Context, plan.Step, engine.Record) error { return nil }

func (waitingRemoval) Remove(context.Context, plan.Step, engine.Record) error { return nil }

// Proves: DESTROY-59, DESTROY-S15, OUTPUT-36
func TestRemovalWaitingForAPlannedInputIsANamedRefusal(t *testing.T) {
	id := "OpenShiftCluster/c2"
	step := plan.Step{ID: id, Object: id, Action: "destroy", Request: "req"}
	state := &engine.State{Records: map[string]engine.Record{id: {Object: id, Request: "req", Creator: "op-apply", Attempt: 1, Outcome: "failed", ApprovedPin: "pin"}}}
	run := engine.Retirement{Operation: &engine.Operation{ID: "op-destroy", Command: "destroy", Plan: &plan.Plan{Steps: []plan.Step{step}}}, State: state, Drivers: map[string]engine.Driver{id: waitingRemoval{}}}
	_, err := run.Preview(t.Context())
	if err == nil {
		t.Fatal("a removal waited for a planned input")
	}
	for _, wrapped := range []error{err, fmt.Errorf("%s: %w", id, engine.RemovalInput(step, fmt.Errorf("%w: a pending credential", engine.AwaitingInput)))} {
		var out bytes.Buffer
		c := &command{App: App{Out: &out, Err: &out}, path: "destroy"}
		c.context, c.output = "lab", "json"
		if exit := c.report(wrapped); exit != 3 {
			t.Fatalf("%v: exit %d %s", wrapped, exit, out.String())
		}
		var doc document
		if json.Unmarshal(out.Bytes(), &doc) != nil || len(doc.Diagnostics) != 1 {
			t.Fatal(out.String())
		}
		d := doc.Diagnostics[0]
		if d.Code != "destroy.input-unavailable" || d.Class != "refused" || d.Next != "bootwright forget --context lab --name "+id+" --dry-run" || !strings.HasPrefix(d.Message, id+": ") || strings.Contains(d.Message, "waiting for a planned input") {
			t.Fatalf("%+v", d)
		}
	}
	if !strings.Contains(err.Error(), "the RAM-only Linux inventory of Machine/m1 is missing or expired") {
		t.Fatal("the refusal lost the input it waited for", err)
	}
}
