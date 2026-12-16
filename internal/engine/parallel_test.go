package engine

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
)

type timedRemoval struct {
	fixture
	start time.Time
	fail  bool
}

func (d *timedRemoval) Remove(ctx context.Context, s plan.Step, r Record) error {
	d.start = time.Now()
	time.Sleep(time.Second)
	if d.fail {
		return errors.New("lost reply")
	}
	d.state = "absent"
	return nil
}

// Proves: DESTROY-15, PLAN-23, PLAN-25, STATE-72.
func TestRetirementParallelBranches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, fail := range []bool{true, false} {
			e := operation()
			e.Operation.Command = "destroy"
			e.State.Records = map[string]Record{}
			for i, s := range e.Operation.Plan.Steps {
				e.Operation.Plan.Steps[i].Action = "destroy"
				e.Drivers[s.ID] = &timedRemoval{fixture: fixture{state: "present"}, fail: fail && s.ID == "b"}
				e.State.Records[s.ID] = Record{Object: s.ID, Identity: s.ID, Outcome: "done", Request: s.Request}
			}
			r := Retirement{State: e.State, Operation: e.Operation, Drivers: e.Drivers, Save: func(s *State) error {
				if _, err := json.Marshal(s); err != nil {
					return err
				}
				if _, ok := s.Records["b"]; ok && s.Records["a"].Outcome != "done" {
					return errors.New("retired provider too early")
				}
				return nil
			}}
			ctx := parallel.WithLimit(t.Context(), 2)
			preview, err := r.Preview(ctx)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			err = r.Execute(ctx, preview)
			if (err != nil) != fail || r.Operation.Complete == fail {
				t.Fatal(err)
			}
			for _, id := range []string{"b", "c"} {
				if !e.Drivers[id].(*timedRemoval).start.Equal(start) {
					t.Fatal("independent branch delayed", id)
				}
			}
			a := e.Drivers["a"].(*timedRemoval)
			if fail {
				if !a.start.IsZero() || len(r.State.Records) != 2 || r.State.Records["b"].Outcome != "retiring" || len(r.State.Retired["c"]) != 1 {
					t.Fatal(r.State)
				}
			} else if !a.start.Equal(start.Add(time.Second)) || len(r.State.Records) != 0 {
				t.Fatal(a.start, r.State)
			}
		}
	})
}

// Proves: PLAN-23, PLAN-25.
func TestPreviewAndApplyLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, limit := range []int{1, 2} {
			e := operation()
			e.Drivers["a"].(*fixture).loseReply = false
			e.Track = func(ctx context.Context, _ int, _ string, _ bool) (context.Context, func(bool)) {
				time.Sleep(time.Second)
				return ctx, func(bool) {}
			}
			ctx := parallel.WithLimit(t.Context(), limit)
			start := time.Now()
			preview := e.Preview(ctx, true)
			elapsed := time.Since(start)
			start = time.Now()
			if err := e.Execute(ctx, preview); err != nil || elapsed != time.Duration(4-limit)*time.Second || time.Since(start) != elapsed {
				t.Fatal(limit, elapsed, time.Since(start), err)
			}
		}
	})
}

// Proves: DESTROY-14, DESTROY-15.
func TestRetirementRejectsOverlappingInventory(t *testing.T) {
	steps := []plan.Step{{ID: "parent", RetireWith: []string{"member"}}, {ID: "member"}}
	r := Retirement{Operation: &Operation{Plan: &plan.Plan{Steps: steps}}, State: &State{}}
	if _, err := r.Preview(t.Context()); err == nil {
		t.Fatal("dispatched overlapping removals")
	}
}
