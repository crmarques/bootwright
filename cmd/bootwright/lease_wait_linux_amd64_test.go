//go:build linux && amd64

package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contextfs"
)

// boundedRunBeside is the real store an apply runs on, where, once armed,
// another Store on the same root takes the context's shared lease as a
// bounded run does, in the gap after the apply's effects released its own,
// and holds it for hold before every later lifecycle mutation goes on. The
// apply's first effect arms it.
type boundedRunBeside struct {
	*contextfs.Store
	other     *contextfs.Store
	armed     *atomic.Bool
	contended *atomic.Int32
	hold      time.Duration
	t         *testing.T
}

func (w boundedRunBeside) contend(name string) {
	if !w.armed.Load() {
		return
	}
	held, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- w.other.RunLifecycle(context.Background(), name, func(lifecycle.RunView) error {
			close(held)
			time.Sleep(w.hold)
			return nil
		})
	}()
	select {
	case <-held:
		w.contended.Add(1)
	case err := <-done:
		w.t.Errorf("the bounded run beside the apply did not take its lease: %+v", diagnostics.Of(err))
	}
}

func (w boundedRunBeside) MutateLifecycle(ctx context.Context, name string, callback func(lifecycle.Transaction) error) error {
	w.contend(name)
	return w.Store.MutateLifecycle(ctx, name, callback)
}

func (w boundedRunBeside) AwaitLifecycle(ctx context.Context, name string, callback func(lifecycle.Transaction) error) error {
	w.contend(name)
	return w.Store.AwaitLifecycle(ctx, name, callback)
}

// An apply over the real store whose closing receipt meets a bounded run's
// lease waits it out and records the receipt succeeded, never
// outcome-unrecorded.
func TestAnApplyBesideABoundedRunRecordsItsReceiptSucceeded(t *testing.T) {
	t.Parallel()
	engine := walkOf(t, "lab-rhel+provided-time")
	beside := boundedRunBeside{Store: engine.repository, other: testRepository(engine.root), armed: new(atomic.Bool), contended: new(atomic.Int32), hold: 200 * time.Millisecond, t: t}
	engine.service = engine.serve(beside)
	engine.runner.fault = func(request lifecycle.RunRequest) (lifecycle.RunResult, error, bool) {
		if request.Operation == "apply" {
			beside.armed.Store(true)
		}
		return lifecycle.RunResult{}, nil, false
	}
	engine.applyWhole()
	beside.armed.Store(false)
	if beside.contended.Load() == 0 {
		t.Fatal("no lifecycle mutation after the apply's effects met the bounded run")
	}
	status, err := engine.service.Status(context.Background(), lifecycle.StatusRequest{ContextName: engine.name, History: true})
	if err != nil || status.History == nil || len(status.History.Invocations) == 0 {
		t.Fatalf("history = %+v (%+v)", status, diagnostics.Of(err))
	}
	invocations := status.History.Invocations
	if outcome := invocations[len(invocations)-1].Receipt.Outcome; outcome != operationstore.InvocationSucceeded {
		t.Fatalf("the receipt reads %s, want %s: %+v", outcome, operationstore.InvocationSucceeded, invocations)
	}
}
