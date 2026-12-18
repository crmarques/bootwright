package engine

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
)

// A driver names an exclusive native resource if independent steps share
// it. The context lock excludes competing operations across processes.
type exclusive interface{ ExclusiveResource() string }

func stepTasks(steps []plan.Step, drivers map[string]Driver, reverse bool) []parallel.Task {
	index := make(map[string]int, len(steps))
	tasks := make([]parallel.Task, len(steps))
	for i, s := range steps {
		index[s.ID] = i
		if reverse && s.Binding != nil {
			tasks[i].Exclude("target/" + s.Target)
			if s.Action == "remove" || s.Action == "detach" {
				if s.Binding.RepositoryRef != "" {
					tasks[i].Exclude("repository/" + s.Binding.RepositoryRef)
				}
			}
		}
		for _, id := range s.RetireWith {
			index[id] = i
		}
		if owner, ok := drivers[s.ID].(exclusive); ok {
			tasks[i].Exclude(owner.ExclusiveResource())
		}
	}
	for i, s := range steps {
		for _, id := range s.Needs {
			j, ok := index[id]
			if !ok || j == i && id != s.ID {
				continue
			}
			if reverse {
				tasks[j].Needs = append(tasks[j].Needs, i)
			} else {
				tasks[i].Needs = append(tasks[i].Needs, j)
			}
		}
		// An unreachable Machine suppresses a redundant SSH probe.
		if j, ok := index[s.Target]; !reverse && s.Action == "ansible" && ok && i != j {
			tasks[i].Needs = append(tasks[i].Needs, j)
		}
	}
	return tasks
}

// Only durable updates and shared cleanup use the journal lock. Stop all
// admission on publication failure, including workers waiting to save intent.
type journal struct {
	sync.Mutex
	ctx    context.Context
	cancel context.CancelCauseFunc
}

func newJournal(ctx context.Context) *journal {
	ctx, cancel := context.WithCancelCause(ctx)
	return &journal{ctx: ctx, cancel: cancel}
}
func (j *journal) write(ctx context.Context, fn func() error) error {
	j.Lock()
	defer j.Unlock()
	if err := context.Cause(j.ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err := fn()
	if err != nil {
		j.cancel(err)
	}
	return err
}

// note saves a best-effort record. Its failure stops no sibling.
func (j *journal) note(ctx context.Context, fn func() error) error {
	j.Lock()
	defer j.Unlock()
	if err := context.Cause(j.ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}

func (e Execution) schedule(ctx context.Context, approved []Decision) error {
	steps := e.Operation.Plan.Steps
	j := newJournal(ctx)
	defer j.cancel(nil)

	err := parallel.Run(j.ctx, stepTasks(steps, e.Drivers, false), parallel.Independent, func(ctx context.Context, i int) error {
		s := steps[i]
		j.Lock()
		rec := e.State.Records[s.ID]
		j.Unlock()
		bounded, stop := context.WithTimeout(ctx, deadline(s))
		defer stop()
		bounded, finish := e.Track.start(bounded, i, s.ID, false)
		trace := &progress{}
		save := func(id string, r Record) error { return j.write(bounded, func() error { return e.record(id, r) }) }
		ok, err := e.executeStep(context.WithValue(bounded, progressKey{}, trace), s, rec, approved[i], save)
		finish(ok && err == nil)
		timedOut := !ok && errors.Is(bounded.Err(), context.DeadlineExceeded)
		if ok {
			return err
		}
		details := trace.result(s, timedOut)
		unproved := errors.Is(err, errStopUnproved) && !timedOut
		if err != nil && !timedOut {
			details.Code = "safety.unknown-state"
			if code, typed := diagnostics.RefusalCode(err); typed {
				details.Code = code
			}
		}
		if unproved {
			details.Check, details.Last = "the effect and its worker", "the effect failed and Bootwright cannot show that its worker stopped"
			if code := trace.effectCode(); code != "" {
				details.Last = "the effect failed (" + code + ") and Bootwright cannot show that its worker stopped"
			}
			if next := e.State.resume(Record{}); next != "" {
				details.Next, details.Remedied = next, true
			}
		}
		if j.note(ctx, func() error { return e.stop(s.ID, details) }) != nil && ctx.Err() == nil {
			details.Cause = strings.TrimSpace(details.Cause + " Bootwright could not save why the step stopped.")
		}
		if err == nil || unproved || timedOut && errors.Is(err, context.DeadlineExceeded) {
			return details
		}
		return err
	})
	if cause := context.Cause(j.ctx); cause != nil {
		return cause
	}
	return err
}

// stop records why a step stopped. An effect of this operation that left
// its record unknown may have run; anything else failed before an effect.
func (e Execution) stop(id string, details *CheckProgress) error {
	stop := Stop{Outcome: "failed", Code: details.Code, Check: details.Check, Last: details.Last, Cause: details.Cause, Next: details.Next, Output: details.Output}
	if r := e.State.Records[id]; r.Operation == e.Operation.ID && r.Outcome != "" && r.Outcome != "done" {
		stop.Output = r.Output
		if r.Outcome != "failed" {
			stop.Outcome = "unknown"
		}
	}
	if e.Operation.Stops == nil {
		e.Operation.Stops = map[string]Stop{}
	}
	e.Operation.Stops[id] = stop
	return e.Save(e.State)
}
