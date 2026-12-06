//go:build linux && amd64

package contextfs

import (
	"context"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"
)

const leaseHold = 300 * time.Millisecond

// holdBoundedRun holds the shared context lease of a bounded run, which diff
// --observe and Machine power take, from another Store on the same root for
// hold, and returns once it is held, with the channel its end is sent on.
func holdBoundedRun(t *testing.T, store *Store, name string, hold time.Duration) <-chan error {
	t.Helper()
	other := New(store.options)
	held, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- other.RunLifecycle(context.Background(), name, func(lifecycle.RunView) error {
			close(held)
			time.Sleep(hold)
			return nil
		})
	}()
	select {
	case <-held:
	case err := <-done:
		t.Fatalf("the bounded run did not take its lease: %+v", diagnostics.Of(err))
	}
	return done
}

func requireBusy(t *testing.T, err error, what string) {
	t.Helper()
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "context.busy" {
		t.Fatalf("%s = %#v", what, reported)
	}
}

// A transaction after effects waits out a bounded run's lease and then
// publishes; past its bound it refuses context.busy.
func TestAPostEffectTransactionWaitsOutABoundedRunsLease(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := rootWaitFixture(t)
	done := holdBoundedRun(t, store, "example", leaseHold)
	started, called := time.Now(), 0
	if err := store.AwaitLifecycle(ctx, "example", func(lifecycle.Transaction) error { called++; return nil }); err != nil {
		t.Fatalf("the transaction after effects refused a briefly held lease: %+v", diagnostics.Of(err))
	}
	if waited := time.Since(started); waited < leaseHold/2 || called != 1 {
		t.Fatalf("the transaction published after %v, called %d times, while the lease was held for %v", waited, called, leaseHold)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	store.leaseWait = 100 * time.Millisecond
	done = holdBoundedRun(t, store, "example", 3*leaseHold)
	started = time.Now()
	err := store.AwaitLifecycle(ctx, "example", func(lifecycle.Transaction) error { called++; return nil })
	requireBusy(t, err, "a transaction past its lease wait")
	if waited := time.Since(started); waited < store.leaseWait || waited >= 3*leaseHold || called != 1 {
		t.Fatalf("the transaction refused after %v (bound %v), called %d times", waited, store.leaseWait, called)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Only the lease refusal before the callback runs is tried again: a callback
// that already ran and failed busy is never repeated.
func TestATransactionWhoseCallbackRanIsNeverRepeated(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	called := 0
	err := store.AwaitLifecycle(context.Background(), "example", func(lifecycle.Transaction) error {
		called++
		return kernel.Busy("a nested lock was held")
	})
	requireBusy(t, err, "a callback that failed busy")
	if called != 1 {
		t.Fatalf("the callback ran %d times", called)
	}
}

// No root holder ever waits for a lease: at every poll of the lease wait the
// root lock is free for another open file description.
func TestNoRootHolderPollsALease(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	var polls, held atomic.Int32
	store.leasePoll = func() {
		polls.Add(1)
		file, err := os.Open(store.options.Root)
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			held.Add(1)
			return
		}
		syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	}
	done := holdBoundedRun(t, store, "example", leaseHold)
	if err := store.AwaitLifecycle(context.Background(), "example", func(lifecycle.Transaction) error { return nil }); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if polls.Load() == 0 || held.Load() != 0 {
		t.Fatalf("the lease wait polled %d times, %d of them holding the root lock", polls.Load(), held.Load())
	}
}
