package parallel

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Proves: PLAN-23, PLAN-24.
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

// Proves: PLAN-23.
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

// Proves: PLAN-23.
func TestNestedBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, limit := range []int{1, 3, 7} {
			var current, peak atomic.Int64
			err := Each(WithLimit(t.Context(), limit), 4, func(ctx context.Context, i int) error {
				return Each(ctx, 5, func(ctx context.Context, i int) error {
					width, release := Borrow(ctx, 2)
					defer release()
					n := current.Add(int64(width))
					defer current.Add(-int64(width))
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

// Proves: PLAN-23.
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
