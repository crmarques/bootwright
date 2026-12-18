package engine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/plan"
)

// refusingAtRun answers the preview, then refuses the login at execution.
type refusingAtRun struct{ observed int }

func (d *refusingAtRun) Observe(context.Context, plan.Step, Record) (Observation, error) {
	d.observed++
	if d.observed == 1 {
		return Observation{State: "absent", Stopped: true}, nil
	}
	return Observation{Note: "The vendor refused the login of Secret/access."}, Remedy{Err: diagnostics.ErrLoginRefused, Next: "bootwright operation resume --context lab --id op"}
}

func (d *refusingAtRun) Act(context.Context, plan.Step, Record) error { return nil }

// Proves: STATE-90, STATE-33
func TestEveryStopRecordsItsOutcomeCauseAndNext(t *testing.T) {
	p := &plan.Plan{Steps: []plan.Step{{ID: "a", Request: "1"}, {ID: "b", Request: "2", Needs: []string{"a"}}, {ID: "c", Request: "3"}, {ID: "d", Request: "4"}}}
	var saved []byte
	e := Execution{State: &State{}, Operation: &Operation{ID: "op", Commit: "base", Plan: p}, Drivers: map[string]Driver{
		"a": &fixture{state: "absent", loseReply: true}, "b": &fixture{state: "absent"}, "c": &refusingAtRun{},
		"d": &causedFailure{fixture{state: "absent"}},
	}, Save: func(s *State) error {
		var err error
		saved, err = json.Marshal(s.Last)
		return err
	}}
	if err := e.Execute(t.Context(), e.Preview(t.Context(), true)); err == nil {
		t.Fatal("stopped steps succeeded")
	}
	stops := e.Operation.Stops
	if a := stops["a"]; a.Outcome != "unknown" || a.Code == "" || a.Next == "" {
		t.Fatal("an effect that may have run is unknown", a)
	}
	if _, ok := stops["b"]; ok {
		t.Fatal("a step that never started has no stop")
	}
	if c := stops["c"]; c.Outcome != "failed" || c.Code != "secrets.login-refused" || c.Next != "bootwright operation resume --context lab --id op" || !strings.Contains(c.Last, "refused the login") {
		t.Fatal("a refusal before the effect fails the step", c)
	}
	if d := stops["d"]; d.Outcome != "failed" || d.Cause != "task: Prove the hostname failed on host managed" || strings.Contains(d.Last+d.Cause, "private") {
		t.Fatal("a failed effect keeps its bounded cause", d)
	}
	var durable Operation
	if err := json.Unmarshal(saved, &durable); err != nil || durable.Stops["c"].Code != "secrets.login-refused" {
		t.Fatal("stops must be saved while the operation runs", err)
	}
	if _, ok := e.State.Records["c"]; ok {
		t.Fatal("a stop before the effect must not change the step's record")
	}
}

// Proves: STATE-79, STATE-90, OUTPUT-34
func TestObservationOutputIsKeptOnlyForAStopOrAnEffect(t *testing.T) {
	p := &plan.Plan{Steps: []plan.Step{{ID: "c", Request: "3"}, {ID: "d", Request: "4"}, {ID: "e", Request: "5"}}}
	e := Execution{State: &State{Records: map[string]Record{"e": {Outcome: "done", Request: "5", Identity: "e", Operation: "old"}}}, Operation: &Operation{ID: "op", Commit: "base", Plan: p},
		Drivers: map[string]Driver{"c": &refusingAtRun{}, "d": &causedFailure{fixture{state: "absent"}}, "e": &fixture{state: "present"}}, Save: func(*State) error { return nil }}
	discarded := map[string]bool{}
	e.Output = func(ctx context.Context, step string) (context.Context, func(bool) string) {
		done := false
		return ctx, func(keep bool) string {
			if done {
				return ""
			}
			done = true
			if !keep {
				discarded[step] = true
				return ""
			}
			return "operations/op/" + step + "/attempt-000001.output"
		}
	}
	_ = e.Execute(t.Context(), e.Preview(t.Context(), true))
	if e.Operation.Stops["c"].Output != "operations/op/c/attempt-000001.output" || e.State.Records["d"].Output != "operations/op/d/attempt-000001.output" || e.Operation.Stops["d"].Output != e.State.Records["d"].Output {
		t.Fatal("the output of a stop or an effect is kept", e.Operation.Stops, e.State.Records)
	}
	if !discarded["e"] || discarded["c"] || discarded["d"] || e.State.Records["e"].Output != "" {
		t.Fatal("an unchanged step keeps no output", discarded)
	}
}
