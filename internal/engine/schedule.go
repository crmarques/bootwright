package engine

import (
	"context"
	"errors"
	"sync"
)

// A driver names an exclusive native resource if independent steps share
// it. The context lock excludes competing operations across processes.
type exclusive interface{ ExclusiveResource() string }

type completion struct {
	progress *CheckProgress
	index    int
	timedOut bool
	done     bool
	err      error
}

func (e Execution) schedule(ctx context.Context, approved []Decision) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	steps := e.Operation.Plan.Steps
	const width = 8
	results := make(chan completion, width)
	running, finished := 0, 0
	// Release each edge once. For an exclusive resource only the first
	// eligible step enters ready until its worker returns.
	remaining := make([]int, len(steps))
	consumers := make(map[string][]int)
	ready := make([]int, 0, len(steps))
	resources := make([]string, len(steps))
	queues := make(map[string][]int)
	enqueue := func(i int) {
		if owner, ok := e.Drivers[steps[i].ID].(exclusive); ok {
			if key := owner.ExclusiveResource(); key != "" {
				resources[i] = key
				queues[key] = append(queues[key], i)
				if len(queues[key]) > 1 {
					return
				}
			}
		}
		ready = append(ready, i)
	}
	for i := range steps {
		remaining[i] = len(steps[i].Needs)
		if remaining[i] == 0 {
			enqueue(i)
		}
		for _, need := range steps[i].Needs {
			consumers[need] = append(consumers[need], i)
		}
	}
	var writes sync.Mutex
	// A failed durable write stops admission before any new intent. Workers
	// already inside a provider are joined before releasing controller holds.
	save := func(id string, r Record) error {
		writes.Lock()
		defer writes.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.record(id, r); err != nil {
			cancel()
			return err
		}
		return nil
	}
	var failure, timeout error
	var stalled *CheckProgress
	for {
		for len(ready) > 0 && running < width && ctx.Err() == nil {
			i := ready[0]
			ready = ready[1:]
			s := steps[i]
			running++
			writes.Lock()
			rec := e.State.Records[s.ID]
			writes.Unlock()
			go func() {
				bounded, stop := context.WithTimeout(ctx, deadline(s))
				defer stop()
				bounded, finish := e.Track.start(bounded, i, s.ID, false)
				trace := &progress{}
				ok, err := e.executeStep(context.WithValue(bounded, progressKey{}, trace), s, rec, approved[i], save)
				timedOut := !ok && errors.Is(bounded.Err(), context.DeadlineExceeded)
				finish(ok && err == nil)
				result := completion{index: i, timedOut: timedOut, done: ok, err: err}
				if !ok {
					result.progress = trace.result(s, timedOut)
				}
				results <- result
			}()
		}
		if running == 0 {
			break
		}
		result := <-results
		running--
		if key := resources[result.index]; key != "" {
			queues[key] = queues[key][1:]
			if len(queues[key]) > 0 {
				ready = append(ready, queues[key][0])
			}
		}
		if result.timedOut && timeout == nil {
			timeout = result.progress
		}
		if !result.done && (stalled == nil || result.progress.Step < stalled.Step) {
			stalled = result.progress
		}
		if result.err != nil && !(result.timedOut && errors.Is(result.err, context.DeadlineExceeded)) && (failure == nil || errors.Is(failure, context.Canceled)) {
			failure = result.err
			cancel()
		}
		if result.done {
			for _, i := range consumers[steps[result.index].ID] {
				remaining[i]--
				if remaining[i] == 0 {
					enqueue(i)
				}
			}
			finished++
		}
	}
	if failure != nil {
		return failure
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if timeout != nil {
		return timeout
	}
	if stalled != nil {
		return stalled
	}
	if finished != len(steps) {
		return errors.New("apply.pending-object: incomplete operation")
	}
	return nil
}
