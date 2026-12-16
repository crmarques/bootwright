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

// Every caller owns one slot. Nested workers can borrow idle slots, but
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

func (b *budget) take(want int) (int, <-chan struct{}) {
	b.Lock()
	defer b.Unlock()
	n := min(b.spare, want)
	b.spare -= n
	if n == 0 && want > 0 {
		if b.changed == nil {
			b.changed = make(chan struct{})
		}
		return 0, b.changed
	}
	return n, nil
}

func (b *budget) release(n int) {
	if n == 0 {
		return
	}
	b.Lock()
	defer b.Unlock()
	b.spare += n
	if b.changed != nil {
		close(b.changed)
		b.changed = nil
	}
}

// Borrow reserves capacity for a provider that dispatches its own batch.
func Borrow(ctx context.Context, want int) (int, func()) {
	b := pool(ctx)
	extra, _ := b.take(max(want-1, 0))
	return 1 + extra, func() { b.release(extra) }
}

func WithLimit(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, limitKey{}, n)
}

type Task struct {
	Needs     []int
	Resources []string // all listed names require exclusive access
}

func (t *Task) Exclude(resource string) {
	if resource != "" && !slices.Contains(t.Resources, resource) {
		t.Resources = append(t.Resources, resource)
	}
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
		remaining[i] = len(t.Needs)
		if remaining[i] == 0 {
			roots = append(roots, i)
		}
		for _, need := range t.Needs {
			if need < 0 || need >= n {
				return errors.New("plan.cycle: invalid dependency")
			}
			consumers[need] = append(consumers[need], i)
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
			return errors.New("plan.cycle: circular dependencies")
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
				_, available = b.take(1)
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
			b.release(1)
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
		if r.err != nil {
			if r.i < first.i {
				first = r
			}
			continue
		}
		for _, i := range consumers[r.i] {
			remaining[i]--
			if remaining[i] == 0 {
				enqueue(i)
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return first.err
}
