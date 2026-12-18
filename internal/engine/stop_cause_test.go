package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/plan"
)

type refusedEffect struct {
	stopped bool
	acted   bool
	err     error
}

func (d *refusedEffect) Observe(context.Context, plan.Step, Record) (Observation, error) {
	return Observation{State: "absent", Stopped: d.stopped || !d.acted, RetrySafe: true}, nil
}

func (d *refusedEffect) Act(context.Context, plan.Step, Record) error {
	d.acted = true
	return d.err
}

type codedCause struct{ cause string }

func (c codedCause) Error() string       { return "private " + c.cause }
func (c codedCause) ActionCause() string { return c.cause }
func (c codedCause) Unwrap() error       { return diagnostics.ErrInstallRefused }

func stoppingRun(d Driver) Execution {
	p := &plan.Plan{Steps: []plan.Step{{ID: "Machine/metal-01", Request: "a"}}}
	return Execution{State: &State{}, CheckStopped: func(plan.Step, Record) error { return errStillRuns }, Operation: &Operation{ID: "op-1", Commit: "base", Plan: p},
		Drivers: map[string]Driver{"Machine/metal-01": d}, Save: func(*State) error { return nil }}
}

func notedOutput(e *Execution, keeps bool) func() []string {
	var mu sync.Mutex
	var lines []string
	e.Output = func(ctx context.Context, step string) (context.Context, func(bool) string) {
		return WithOutputNote(ctx, func(line string) bool {
			mu.Lock()
			defer mu.Unlock()
			if keeps {
				lines = append(lines, line)
			}
			return keeps
		}), func(bool) string { return "operations/op-1/attempt.output" }
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return lines
	}
}

// Proves: SAFETY-63, OUTPUT-33.
func TestAnUnprovedStopCarriesTheEffectsCauseAndResume(t *testing.T) {
	e := stoppingRun(&refusedEffect{err: codedCause{"task: Check the bound keys failed on host placement"}})
	err := e.Execute(t.Context(), e.Preview(t.Context(), true))
	var stalled *CheckProgress
	if !errors.As(err, &stalled) {
		t.Fatalf("the stop lost its account: %v", err)
	}
	if stalled.Code != "safety.unknown-state" || !stalled.Remedied || stalled.Next != "bootwright operation resume --context <context> --id op-1" {
		t.Fatalf("%+v", stalled)
	}
	if stalled.Cause != "task: Check the bound keys failed on host placement" || !strings.Contains(stalled.Last, "os.install-refused") || strings.Contains(err.Error(), "private") {
		t.Fatalf("the effect's own account is lost: %v", err)
	}
	stop := e.Operation.Stops["Machine/metal-01"]
	if stop.Outcome != "unknown" || stop.Cause != stalled.Cause || stop.Next != stalled.Next {
		t.Fatalf("the saved stop differs: %+v", stop)
	}
}

// Proves: OS-73, PLAN-73.
func TestAProvedFailureKeepsTheEffectsCode(t *testing.T) {
	e := stoppingRun(&refusedEffect{stopped: true, err: codedCause{"task: Check the bound keys failed on host placement"}})
	err := e.Execute(t.Context(), e.Preview(t.Context(), true))
	var stalled *CheckProgress
	if !errors.As(err, &stalled) || stalled.Code != "os.install-refused" || stalled.Cause == "" {
		t.Fatalf("the failed step lost its code: %v", err)
	}
	if rec := e.State.Records["Machine/metal-01"]; rec.Outcome != "failed" || rec.StopRequired {
		t.Fatalf("%+v", rec)
	}
	if stop := e.Operation.Stops["Machine/metal-01"]; stop.Outcome != "failed" || stop.Code != "os.install-refused" {
		t.Fatalf("%+v", stop)
	}
}

// Proves: OUTPUT-38.
func TestBootwrightsOwnErrorEndsTheRetainedOutput(t *testing.T) {
	e := stoppingRun(&refusedEffect{err: errors.New("installer identity or inputs unverified\nsecond line")})
	lines := notedOutput(&e, true)
	err := e.Execute(t.Context(), e.Preview(t.Context(), true))
	var stalled *CheckProgress
	if !errors.As(err, &stalled) || stalled.Cause != ownFailure {
		t.Fatalf("a Go error left no pointer to its output: %v", err)
	}
	got := lines()
	if len(got) != 1 || got[0] != "# bootwright: the effect failed: installer identity or inputs unverified\\nsecond line\n" {
		t.Fatalf("%q", got)
	}
	long := &refusedEffect{err: errors.New(strings.Repeat("é", maxNote))}
	e = stoppingRun(long)
	lines = notedOutput(&e, true)
	_ = e.Execute(t.Context(), e.Preview(t.Context(), true))
	if got := lines(); len(got) != 1 || len(got[0]) > maxNote+64 || !strings.HasSuffix(got[0], " [cut]\n") || !strings.Contains(got[0], "é") {
		t.Fatalf("an unbounded note: %d", len(got[0]))
	}
}

// Proves: OUTPUT-38, SAFETY-63.
func TestAnUnwrittenNoteNamesNoRetainedOutput(t *testing.T) {
	e := stoppingRun(&refusedEffect{err: errors.New("installer identity or inputs unverified")})
	_ = notedOutput(&e, false)
	err := e.Execute(t.Context(), e.Preview(t.Context(), true))
	var stalled *CheckProgress
	if !errors.As(err, &stalled) || stalled.Cause == ownFailure {
		t.Fatalf("the cause points to a line the output never kept: %v", err)
	}
}
