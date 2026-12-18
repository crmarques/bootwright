package engine

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/plan"
)

type refusalDriver struct {
	fixture
	err error
}

func (d *refusalDriver) Observe(context.Context, plan.Step, Record) (Observation, error) {
	return Observation{}, d.err
}

// Proves: ARCHITECTURE-20, ARCHITECTURE-S7
// Neither a vendor message nor the spelling of its
// suffix can choose the diagnostic returned to the operator.
func TestObservationRefusal(t *testing.T) {
	e := operation()
	e.Drivers["a"] = &refusalDriver{err: fmt.Errorf("provider detail: %w", diagnostics.ErrForeign)}
	if d := e.Preview(t.Context(), true)[0]; d.Reason != "safety.foreign" || d.Decision != "blocked" {
		t.Fatalf("lost typed refusal: %+v", d)
	}
	for _, err := range []error{errors.New("safety.foreign"), errors.New("raw vendor output: versions.release-not-accepted")} {
		e := operation()
		d := &refusalDriver{err: err}
		e.Drivers["a"] = d
		decisions := e.Preview(t.Context(), true)
		if decisions[0].Reason != "safety.unknown-state" || decisions[0].Decision != "blocked" {
			t.Errorf("untrusted error affected decision: %+v", decisions[0])
		}
		if e.Execute(t.Context(), decisions) == nil || d.calls != 0 {
			t.Fatal("acted after refusal")
		}
	}
}

// Proves: ACCESS-4, ACCESS-18, SAFETY-8.
func TestPreviewBlockedLogin(t *testing.T) {
	e := operation()
	const host = "Machine/test"
	e.Operation.Plan.Steps[0].ID = host
	e.Operation.Plan.Steps[1] = plan.Step{ID: "b", Action: "ansible", Target: host, Needs: []string{host}}
	e.Drivers[host] = &refusalDriver{err: diagnostics.ErrAccessNotReady}
	e.Drivers["b"] = nil
	d := e.Preview(t.Context(), true)
	if d[0].Reason != "access.not-ready" || d[1].Decision != "prepare" || d[1].Reason != "waiting for SSH access to "+host || d[2].Decision != "create" {
		t.Fatal(d)
	}
	if e.Execute(t.Context(), d) == nil {
		t.Fatal("approved blocked machine")
	}
}

// A Machine powered on after the preview blocks its own step with the
// refusal and the fixed note; only the steps that need it stay undone.
//
// Proves: MACHINES-58, SAFETY-26.
func TestABlockAtExecutionNamesItsReason(t *testing.T) {
	ctx := t.Context()
	e := operation()
	e.Drivers["a"] = &fixture{state: "absent"}
	decisions := e.Preview(ctx, true)
	e.Drivers["a"] = &refusalDriver{err: Remedy{Err: fmt.Errorf("%w: powered on", diagnostics.ErrMachineOn), Next: "bootwright machine power stop --context trial --name a"}}
	err := e.Execute(ctx, decisions)
	var stalled *CheckProgress
	if !errors.As(err, &stalled) || stalled.Code != "safety.machine-on" || stalled.Step != "a" {
		t.Fatalf("lost the execution-time refusal: %v", err)
	}
	if stalled.Next != "bootwright machine power stop --context trial --name a" || !stalled.Remedied {
		t.Fatal("the block must name the refusal's own command", stalled.Next)
	}
	if e.State.Records["b"].Outcome != "" || e.State.Records["c"].Outcome != "done" {
		t.Fatal("a blocked step must stop only its dependents", e.State.Records)
	}
}
