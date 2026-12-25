package parallel

import (
	"context"
	"errors"
	"maps"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Proves: BUILD-9, BUILD-10
func TestDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tasks := []Task{{}, {Resources: []string{"lock"}}, {Resources: []string{"lock"}}, {Needs: []int{1}}, {Needs: []int{0}}}
		start := time.Now()
		var began [5]time.Duration
		fail := errors.New("unknown")
		err := Run(WithLimit(t.Context(), 2), tasks, Independent, func(ctx context.Context, i int) error {
			began[i] = time.Since(start)
			if i == 0 {
				time.Sleep(4 * time.Second)
				return fail
			}
			time.Sleep(time.Second)
			return nil
		})
		if err != fail || began[1] != 0 || began[2]+began[3] != 3*time.Second || began[4] != 0 || time.Since(start) != 4*time.Second {
			t.Fatal(err, began)
		}
		tasks[0].Needs = []int{4}
		if Run(t.Context(), tasks, Independent, func(context.Context, int) error { t.Error("ran cyclic plan"); return nil }) == nil {
			t.Fatal("accepted cycle")
		}
	})
}

// What only follows on others starts when they ended: after a failure, and when one of them never starts.
//
// Proves: BUILD-9, HANDOVER-2
func TestAfterAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const failed, waits, waitsToo, slow, after, needsAfter = 0, 1, 2, 3, 4, 5
		tasks := make([]Task, 6)
		tasks[waits].Needs, tasks[waitsToo].Needs = []int{failed}, []int{slow, waits}
		tasks[after] = Task{After: []int{failed, waits, waitsToo, slow}, Needs: []int{slow}, Resources: []string{"lock"}}
		tasks[needsAfter].Needs = []int{after}
		tasks[slow].Resources = []string{"lock"}
		for _, policy := range []Policy{Independent, StopOnError} {
			start, began := time.Now(), map[int]time.Duration{}
			var mu sync.Mutex
			err := Run(t.Context(), tasks, policy, func(ctx context.Context, i int) error {
				mu.Lock()
				began[i] = time.Since(start)
				mu.Unlock()
				if i == failed {
					return errors.New("stop")
				}
				time.Sleep(time.Second)
				return nil
			})
			want := map[int]time.Duration{failed: 0, slow: 0, after: time.Second, needsAfter: 2 * time.Second}
			if policy == StopOnError {
				delete(want, after)
				delete(want, needsAfter)
			}
			if err == nil || !maps.Equal(began, want) {
				t.Errorf("policy %d: %v, began %v", policy, err, began)
			}
		}
		tasks[slow].After = []int{needsAfter}
		if Run(t.Context(), tasks, Independent, func(context.Context, int) error { t.Error("ran cyclic plan"); return nil }) == nil {
			t.Error("accepted cycle")
		}
	})
}

// Proves: BUILD-9
func TestLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, n := range []int{0, 1, 3, 1000000000} {
			ctx := t.Context()
			if n != 0 {
				ctx = WithLimit(ctx, n)
			} else {
				n = 16
			}
			start := time.Now()
			if err := Each(ctx, 17, func(context.Context, int) error { time.Sleep(time.Second); return nil }); err != nil || time.Since(start) != time.Duration((17+n-1)/n)*time.Second {
				t.Fatal(n, err, time.Since(start))
			}
		}
	})
}

// Proves: BUILD-9
func TestNestedBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, limit := range []int{1, 3, 7} {
			var current, peak atomic.Int64
			err := Each(WithLimit(t.Context(), limit), 4, func(ctx context.Context, i int) error {
				return Each(ctx, 5, func(ctx context.Context, i int) error {
					n := current.Add(1)
					defer current.Add(-1)
					for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
					}
					time.Sleep(time.Second)
					return nil
				})
			})
			if err != nil || peak.Load() != int64(limit) || current.Load() != 0 {
				t.Fatal(err, limit, peak.Load())
			}
		}
	})
}

// Proves: CONTEXT-21, BUILD-17
func TestStopAndDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, cancelled := range []bool{false, true} {
			ctx, cancel := context.WithCancel(WithLimit(t.Context(), 2))
			started := make(chan struct{})
			joined := false
			err := Run(ctx, make([]Task, 6), StopOnError, func(ctx context.Context, i int) error {
				switch i {
				case 0:
					<-started
					if cancelled {
						cancel()
					}
					return errors.New("stop")
				case 1:
					close(started)
					time.Sleep(time.Second)
					joined = true
				default:
					t.Error("admitted after failure")
				}
				return nil
			})
			cancel()
			if err == nil || !joined {
				t.Fatal(err, joined)
			}
		}
	})
}
