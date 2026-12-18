package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/plan"
)

type waitingDriver struct{ fixture }

func (d *waitingDriver) Act(ctx context.Context, _ plan.Step, _ Record) error {
	d.calls++
	ReportCheck(ctx, Child, true)
	<-ctx.Done()
	return ctx.Err()
}

func TestTimeoutBlocksOnlyDependents(t *testing.T) {
	e := operation()
	e.Operation.Plan.Steps[0].Timeout = "50ms"
	d := &waitingDriver{fixture{state: "absent"}}
	e.Drivers["a"] = d
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err := e.Execute(ctx, e.Preview(ctx, true))
	if err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), "50ms") || d.calls != 1 {
		t.Fatalf("missing native time limit: %v", err)
	}
	var stalled *CheckProgress
	if !errors.As(err, &stalled) || !strings.Contains(stalled.Check, "child") || stalled.Next == "" || stalled.Step != "a" {
		t.Fatal(err)
	}
	records := e.State.Records
	if records["a"].Outcome != "unknown" || records["b"].Outcome != "" || records["c"].Outcome != "done" {
		t.Fatal(records)
	}
	if next := e.Preview(ctx, true); next[0].Decision != "blocked" {
		t.Fatal("unproven timeout was retried")
	}
}

type causedFailure struct{ fixture }

type playCause string

func (c playCause) Error() string       { return "private " + string(c) }
func (c playCause) ActionCause() string { return string(c) }

func (d *causedFailure) Act(context.Context, plan.Step, Record) error {
	d.calls++
	return playCause("task: Prove the hostname failed on host managed")
}

// Proves: OUTPUT-33.
func TestFailedEffectCauseReachesTheStoppedStep(t *testing.T) {
	e := operation()
	e.Drivers["a"] = &causedFailure{fixture{state: "absent"}}
	e.Drivers["c"] = &fixture{state: "absent", loseReply: true}
	err := e.Execute(t.Context(), e.Preview(t.Context(), true))
	var stalled *CheckProgress
	if !errors.As(err, &stalled) {
		t.Fatal(err)
	}
	if !strings.Contains(err.Error(), "the effect failed: task: Prove the hostname failed on host managed") || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	if strings.Contains(err.Error(), "reply lost") {
		t.Fatal("an unbounded error reached the step", err)
	}
}

type outputKey struct{}

// Proves: OUTPUT-34, STATE-79.
func TestRecordPointsAtTheAttemptOutput(t *testing.T) {
	e := operation()
	opened, released := map[string]bool{}, 0
	var seen []string
	e.Drivers["a"] = &causedFailure{fixture{state: "absent"}}
	var mu sync.Mutex
	e.Output = func(ctx context.Context, step string) (context.Context, func(bool) string) {
		mu.Lock()
		opened[step] = true
		mu.Unlock()
		done := false
		return context.WithValue(ctx, outputKey{}, step), func(keep bool) string {
			if done || !keep {
				done = true
				return ""
			}
			done = true
			mu.Lock()
			released++
			mu.Unlock()
			return "operations/op/" + step + "/attempt-000001.output"
		}
	}
	e.Drivers["c"] = &observedContext{fixture: fixture{state: "absent"}, seen: &seen}
	_ = e.Execute(t.Context(), e.Preview(t.Context(), true))
	if e.State.Records["a"].Output != "operations/op/a/attempt-000001.output" || e.State.Records["c"].Output != "operations/op/c/attempt-000001.output" {
		t.Fatal(e.State.Records)
	}
	if !opened["a"] || !opened["c"] || opened["b"] || released != 2 || len(seen) != 1 || seen[0] != "c" {
		t.Fatal(opened, released, seen)
	}
}

type observedContext struct {
	fixture
	seen *[]string
}

func (d *observedContext) Act(ctx context.Context, s plan.Step, r Record) error {
	step, _ := ctx.Value(outputKey{}).(string)
	*d.seen = append(*d.seen, step)
	return d.fixture.Act(ctx, s, r)
}

func TestInvalidDeadlineStopsBeforeIntent(t *testing.T) {
	for _, value := range []string{"broken", "0s", "-1m"} {
		e := operation()
		e.Operation.Plan.Steps[2].Timeout = value
		if e.Execute(t.Context(), e.Preview(t.Context(), true)) == nil || e.State.Last != nil {
			t.Fatal("invalid deadline reached execution")
		}
	}
}

func (d *waitingDriver) Remove(ctx context.Context, s plan.Step, r Record) error {
	return d.Act(ctx, s, r)
}

func TestRetirementDeadlineRetainsIdentity(t *testing.T) {
	step := plan.Step{ID: "vm", Action: "destroy", Request: "req", Timeout: "50ms"}
	d := &waitingDriver{fixture{state: "present"}}
	run := Retirement{
		State:     &State{Records: map[string]Record{"vm": {Identity: "vm", Request: "req", Outcome: "done"}}},
		Operation: &Operation{ID: "remove", Command: "destroy", Plan: &plan.Plan{Steps: []plan.Step{step}}},
		Drivers:   map[string]Driver{"vm": d}, Save: func(*State) error { return nil },
	}
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	decisions, err := run.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = run.Execute(ctx, decisions)
	rec := run.State.Records["vm"]
	if err == nil || !strings.Contains(err.Error(), "50ms") || rec.Outcome != "retiring" || rec.Identity != "vm" || run.Operation.Complete {
		t.Fatal("retirement lost outstanding intent", err)
	}
}

type deniedCheck struct {
	fixture
	check Check
}

func (d *deniedCheck) Observe(ctx context.Context, s plan.Step, r Record) (Observation, error) {
	ReportCheck(ctx, d.check, false)
	return Observation{}, errors.New("private response")
}
func TestBlockedPreviewChecks(t *testing.T) {
	for _, check := range []Check{Subscription, Storage, Child} {
		e := operation()
		e.Drivers["a"] = &deniedCheck{check: check}
		d := e.Preview(t.Context(), true)[0]
		if d.Decision != "blocked" || d.Progress.Step != "a" || d.Progress.Next == "" || strings.Contains(d.Progress.Error(), "private") {
			t.Fatal(d)
		}
	}
}
