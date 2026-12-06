//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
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

// An interrupt during the lease wait ends it at once without running the
// callback, while a context interrupted before the first try still makes that
// one try, as an interrupted apply's closing receipt does.
func TestAnInterruptEndsTheLeaseWait(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	polled := make(chan struct{}, 1)
	store.leasePoll = func() {
		select {
		case polled <- struct{}{}:
		default:
		}
	}
	done := holdBoundedRun(t, store, "example", 3*leaseHold)
	go func() { <-polled; cancel() }()
	started, called := time.Now(), 0
	err := store.AwaitLifecycle(ctx, "example", func(lifecycle.Transaction) error { called++; return nil })
	requireBusy(t, err, "an interrupted lease wait")
	if waited := time.Since(started); waited >= leaseHold || called != 0 {
		t.Fatalf("the interrupted wait ended after %v, called %d times", waited, called)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := store.AwaitLifecycle(ctx, "example", func(lifecycle.Transaction) error { called++; return nil }); err != nil || called != 1 {
		t.Fatalf("an interrupted context's single try = %+v, called %d times", diagnostics.Of(err), called)
	}
}

func TestAnInterruptCancelsTheFirstLeaseTry(t *testing.T) {
	t.Parallel()
	store := &Store{leaseWait: 300 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- awaitLease(ctx, store, "example", func(attempt context.Context, _ *leaseHeld) error {
			close(entered)
			<-attempt.Done()
			return attempt.Err()
		})
	}()
	<-entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelling the first lease try returned %v", err)
	}
}

// The lease wait is a hard bound: a try that meets the root lock held past it
// refuses context.busy at the bound, not after a whole root lock wait.
func TestTheLeaseWaitBoundsTheRootWaitOfATry(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	store.leaseWait = 100 * time.Millisecond
	root, err := os.Open(store.options.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := syscall.Flock(int(root.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	err = store.AwaitLifecycle(context.Background(), "example", func(lifecycle.Transaction) error { return nil })
	syscall.Flock(int(root.Fd()), syscall.LOCK_UN)
	requireBusy(t, err, "a try past the lease wait")
	if waited := time.Since(started); waited >= 10*store.leaseWait {
		t.Fatalf("the try refused after %v, past its %v bound", waited, store.leaseWait)
	}
}

// While the lease's holder record names a live holder, the wait polls that
// record and takes no exclusive root transaction, so it neither costs a whole
// transaction per poll nor makes a logs poll meet a held root; it tries again
// once the record is gone.
func TestALeaseWaitTriesAgainOnlyOnceItsHolderIsGone(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	var tries atomic.Int32
	store.leasePoll = func() { tries.Add(1) }
	done := holdBoundedRun(t, as(store, "diff"), "example", 3*leaseHold)
	if err := store.AwaitLifecycle(context.Background(), "example", func(lifecycle.Transaction) error { return nil }); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if count := tries.Load(); count > 3 {
		t.Fatalf("the wait took the root %d times while the holder's record named it", count)
	}
}
