package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// contendedWorkspace is a store whose context lease another command, a
// bounded run, takes once armed: a lifecycle mutation then refuses
// context.busy at once, as the store's does, while a mutation after effects
// waits the lease out, which costs it wait.
type contendedWorkspace struct {
	*testWorkspace
	armed   *atomic.Bool
	awaited *atomic.Int32
	wait    time.Duration
	waiting *func()
}

func contend(h *harness, wait time.Duration) contendedWorkspace {
	w := contendedWorkspace{testWorkspace: h.workspace, armed: new(atomic.Bool), awaited: new(atomic.Int32), wait: wait, waiting: new(func())}
	h.reconfigure(func(c *TestConfig) { c.Workspace = w })
	return w
}

func (w contendedWorkspace) MutateLifecycle(ctx context.Context, name string, callback func(Transaction) error) error {
	if w.armed.Load() {
		return contexts.MutationBusy(name)
	}
	return w.testWorkspace.MutateLifecycle(ctx, name, callback)
}

func (w contendedWorkspace) AwaitLifecycle(ctx context.Context, name string, callback func(Transaction) error) error {
	if w.armed.Load() {
		if ctx.Err() != nil {
			return contexts.MutationBusy(name)
		}
		w.awaited.Add(1)
		if *w.waiting != nil {
			(*w.waiting)()
		}
		select {
		case <-ctx.Done():
			return contexts.MutationBusy(name)
		case <-time.After(w.wait):
		}
	}
	return w.testWorkspace.MutateLifecycle(ctx, name, callback)
}

func receiptOutcome(t *testing.T, h *harness) operationstore.InvocationOutcome {
	t.Helper()
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: testContextName, History: true})
	if err != nil || status.History == nil || len(status.History.Invocations) == 0 {
		t.Fatalf("history = %+v (%v)", status, err)
	}
	return status.History.Invocations[0].Receipt.Outcome
}

// An apply whose closing receipt meets a bounded run's lease, taken in the gap
// after its effects released its own, waits it out and records its receipt
// succeeded instead of reporting its outcome unrecorded.
func TestAClosingReceiptWaitsOutABoundedRunsLease(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha")
	w := contend(h, 0)
	h.capability.hold = func(string) { w.armed.Store(true) }
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the apply = %+v (%+v)", result, diagnostics.Of(err))
	}
	if w.awaited.Load() == 0 {
		t.Fatal("the apply closed its receipt without meeting the held lease")
	}
	w.armed.Store(false)
	if outcome := receiptOutcome(t, h); outcome != operationstore.InvocationSucceeded {
		t.Fatalf("the receipt reads %s, want %s", outcome, operationstore.InvocationSucceeded)
	}
}

// An interrupted apply records its receipt without waiting for a held lease,
// so an interrupt never adds the lease wait to the command's end.
func TestAnInterruptedApplyRecordsItsReceiptWithoutWaiting(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha")
	w := contend(h, 5*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.capability.hold = func(string) {
		w.armed.Store(true)
		cancel()
	}
	h.capability.errorFor = map[string]error{"alpha": context.Canceled}
	started := time.Now()
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("an interrupted apply reported success")
	}
	if took := time.Since(started); took > time.Second || w.awaited.Load() != 0 {
		t.Fatalf("the interrupted apply took %v and waited %d times for the lease", took, w.awaited.Load())
	}
}

// A completed removal gives back what it owned in a transaction after its
// effects, which waits out a bounded run's lease instead of leaving the
// finalization owed.
func TestCompleteRemovalWaitsOutABoundedRunsLease(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha")
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	w := contend(h, 0)
	h.capability.destroyHold = func(string) { w.armed.Store(true) }
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("the destroy beside a held lease = %+v", diagnostics.Of(err))
	}
	if w.awaited.Load() == 0 || !bytes.Equal(h.workspace.evidence, killPristine(t)) {
		t.Fatalf("the removal awaited %d times and left evidence %q", w.awaited.Load(), h.workspace.evidence)
	}
}

// A registration that provably failed gives back the evidence it raised in a
// transaction that waits out a bounded run's lease.
func TestRestoreEvidenceWaitsOutABoundedRunsLease(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha")
	w := contend(h, 0)
	h.workspace.area.landing = func(operation, target string, _ map[string][]byte) error {
		if operation == "replace" && target == "index.json" {
			w.armed.Store(true)
			return errors.New("interrupted")
		}
		return nil
	}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err == nil {
		t.Fatal("an interrupted registration reported success")
	}
	if slices.ContainsFunc(diagnostics.Of(err), func(d diagnostics.Diagnostic) bool { return d.Code == contexts.ContextBusy.Code }) ||
		strings.Contains(err.Error(), "holds a lease") {
		t.Fatalf("the restoration refused busy: %+v", diagnostics.Of(err))
	}
	if w.awaited.Load() == 0 || !bytes.Equal(h.workspace.evidence, killPristine(t)) {
		t.Fatalf("the restoration awaited %d times and left evidence %q", w.awaited.Load(), h.workspace.evidence)
	}
}

// An interrupt during the lease wait of a transaction after effects ends the
// wait at once, so it never adds the lease wait to the command's end, and the
// records stay as a refusal past the bound leaves them: the apply's receipt
// unrecorded, a failed registration's running evidence and a completed
// removal's finalization owed.
func TestAnInterruptEndsTheLeaseWait(t *testing.T) {
	t.Parallel()
	running := func(t *testing.T, verb reconciliation.Verb) []byte {
		return evidenceBytes(t, verb, reconciliation.OperationRunning)
	}
	interrupted := func(t *testing.T, h *harness, w contendedWorkspace, run func(context.Context) error) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		*w.waiting = cancel
		started := time.Now()
		if err := run(ctx); err == nil {
			t.Fatal("an interrupted invocation reported success")
		}
		if took := time.Since(started); took > 5*time.Second || w.awaited.Load() == 0 {
			t.Fatalf("the invocation took %v and waited %d times for the lease", took, w.awaited.Load())
		}
		w.armed.Store(false)
	}
	t.Run("closing receipt", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "alpha")
		w := contend(h, time.Minute)
		h.capability.hold = func(string) { w.armed.Store(true) }
		interrupted(t, h, w, func(ctx context.Context) error {
			_, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
			return err
		})
		if outcome := receiptOutcome(t, h); outcome != operationstore.InvocationOpen {
			t.Fatalf("the receipt reads %s, want it unrecorded", outcome)
		}
	})
	t.Run("restored evidence", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "alpha")
		w := contend(h, time.Minute)
		h.workspace.area.landing = func(operation, target string, _ map[string][]byte) error {
			if operation == "replace" && target == "index.json" {
				w.armed.Store(true)
				return errors.New("interrupted")
			}
			return nil
		}
		interrupted(t, h, w, func(ctx context.Context) error {
			_, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
			return err
		})
		if !bytes.Equal(h.workspace.evidence, running(t, reconciliation.Apply)) {
			t.Fatalf("the restoration left evidence %q", h.workspace.evidence)
		}
	})
	t.Run("completed removal", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "alpha")
		if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
			t.Fatal(err)
		}
		w := contend(h, time.Minute)
		h.capability.destroyHold = func(string) { w.armed.Store(true) }
		interrupted(t, h, w, func(ctx context.Context) error {
			_, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
			return err
		})
		if !bytes.Equal(h.workspace.evidence, running(t, reconciliation.Destroy)) {
			t.Fatalf("the removal left evidence %q", h.workspace.evidence)
		}
	})
	t.Run("finalized removal", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "alpha")
		ctx := context.Background()
		if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
			t.Fatal(err)
		}
		h.binder.releaseErr = errors.New("the custody store refused the release")
		if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
			t.Fatal("a removal whose release failed reported success")
		}
		h.binder.releaseErr = nil
		w := contend(h, time.Minute)
		h.binder.kill = func(string) error { w.armed.Store(true); return nil }
		interrupted(t, h, w, func(ctx context.Context) error {
			_, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
			return err
		})
		if !bytes.Equal(h.workspace.evidence, running(t, reconciliation.Destroy)) {
			t.Fatalf("the finalization left evidence %q", h.workspace.evidence)
		}
	})
}
