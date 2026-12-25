// Package parallel dispatches independent work within one invocation.
// Callers own authorization, resource identity and durable state.
package parallel

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
)

const Default = 16

type limitKey struct{}
type budgetKey struct{}

// Every caller owns one slot. Nested workers can take idle slots, but
// never wait for another slot while holding their own.
type budget struct {
	sync.Mutex
	spare   int
	changed chan struct{}
}

func pool(ctx context.Context) *budget {
	if b, ok := ctx.Value(budgetKey{}).(*budget); ok {
		return b
	}
	n, _ := ctx.Value(limitKey{}).(int)
	if n <= 0 {
		n = Default
	}
	return &budget{spare: n - 1}
}

// take gives a slot. When none is idle, it gives a channel that is closed as soon as one is.
func (b *budget) take() <-chan struct{} {
	b.Lock()
	defer b.Unlock()
	if b.spare > 0 {
		b.spare--
		return nil
	}
	if b.changed == nil {
		b.changed = make(chan struct{})
	}
	return b.changed
}

func (b *budget) release() {
	b.Lock()
	defer b.Unlock()
	b.spare++
	if b.changed != nil {
		close(b.changed)
		b.changed = nil
	}
}

func WithLimit(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, limitKey{}, n)
}

type Task struct {
	Needs     []int    // these must end well before it starts
	After     []int    // these must only end before it starts
	Resources []string // all listed names require exclusive access
}

type Policy int

const (
	Independent Policy = iota // skip only dependents of failed tasks
	StopOnError               // finish in-flight tasks but admit no further work
)

func Each(ctx context.Context, n int, work func(context.Context, int) error) error {
	return Run(ctx, make([]Task, n), Independent, work)
}

// Run joins every worker. Results and errors are indexed by input order.
// Validate the whole graph before admitting even an unrelated root.
func Run(ctx context.Context, tasks []Task, policy Policy, work func(context.Context, int) error) error {
	n := len(tasks)
	if n == 0 || ctx.Err() != nil {
		return ctx.Err()
	}
	b := pool(ctx)
	remaining := make([]int, n)
	consumers := make([][]int, n)
	var roots []int
	for i, t := range tasks {
		before := slices.Concat(t.Needs, t.After)
		remaining[i] = len(before)
		if remaining[i] == 0 {
			roots = append(roots, i)
		}
		for _, one := range before {
			if one < 0 || one >= n {
				return errors.New("build.circle: invalid dependency")
			}
			consumers[one] = append(consumers[one], i)
		}
	}
	if len(roots) != n {
		counts := slices.Clone(remaining)
		order := slices.Clone(roots)
		for k := 0; k < len(order); k++ {
			for _, i := range consumers[order[k]] {
				counts[i]--
				if counts[i] == 0 {
					order = append(order, i)
				}
			}
		}
		if len(order) != n {
			return errors.New("build.circle: circular dependencies")
		}
	}
	ready := make([]int, 0, n)
	waiting := map[string][]int{}
	enqueue := func(i int) {
		for _, key := range tasks[i].Resources {
			waiting[key] = append(waiting[key], i)
			if len(waiting[key]) > 1 {
				remaining[i]++
			}
		}
		if remaining[i] == 0 {
			ready = append(ready, i)
		}
	}
	for _, i := range roots {
		enqueue(i)
	}
	skipped := make([]bool, n)
	var ended func(i int, failed bool)
	ended = func(i int, failed bool) { // what needs a failed task never starts, so that has ended too
		for _, next := range consumers[i] {
			if failed && !skipped[next] && slices.Contains(tasks[next].Needs, i) {
				skipped[next] = true
				ended(next, true)
			}
			remaining[next]--
			if remaining[next] == 0 && !skipped[next] {
				enqueue(next)
			}
		}
	}
	type result struct {
		i   int
		err error
	}
	done := make(chan result)
	worker := context.WithValue(ctx, budgetKey{}, b)
	running := 0
	first := result{i: n}
	var halted atomic.Bool
	for {
		var available <-chan struct{}
		for len(ready) > 0 && ctx.Err() == nil && !halted.Load() {
			if running > 0 {
				available = b.take()
				if available != nil {
					break
				}
			}
			i := ready[0]
			ready = ready[1:]
			running++
			go func() {
				err := work(worker, i)
				if err != nil && policy == StopOnError {
					halted.Store(true)
				}
				done <- result{i, err}
			}()
		}
		if running == 0 {
			break
		}
		var r result
		select {
		case <-available:
			continue
		case r = <-done:
		}
		running--
		if running > 0 {
			b.release()
		}
		for _, key := range tasks[r.i].Resources {
			waiting[key] = waiting[key][1:]
			if len(waiting[key]) > 0 {
				i := waiting[key][0]
				remaining[i]--
				if remaining[i] == 0 {
					ready = append(ready, i)
				}
			}
		}
		if r.err != nil && r.i < first.i {
			first = r
		}
		ended(r.i, r.err != nil)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return first.err
}
