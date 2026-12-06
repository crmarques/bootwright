package lifecycle

import (
	"context"
	"errors"
	"os"
	"path"
	"slices"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// unsettledRun leaves an operation whose first block failed and whose second,
// which depends on it, is still pending, and returns the invocation a start
// of either runs under.
func unsettledRun(t *testing.T, h *harness) invocation {
	t.Helper()
	operation, plan := currentRecord(t, h)
	return invocation{store: storeOf(h), operation: operation, plan: plan}
}

func frozenBlock(t *testing.T, run invocation, id string) reconciliation.Block {
	t.Helper()
	block, ok := run.plan.Block(id)
	if !ok {
		t.Fatalf("the frozen plan holds no block %s", id)
	}
	return block
}

func requireUnstarted(t *testing.T, run invocation, id string, state reconciliation.BlockState, attempts int) {
	t.Helper()
	ctx := context.Background()
	record, err := run.store.Block(ctx, run.operation.ID, id)
	if err != nil || record.State != state || record.Attempts != attempts {
		t.Fatalf("the refused start left %s %+v, %v; want %s with %d attempts", id, record, err, state, attempts)
	}
	if _, err := storeIn(run).Attempt(ctx, run.operation.ID, id, attempts+1); err == nil {
		t.Fatalf("the refused start recorded attempt %d of %s", attempts+1, id)
	}
}

func storeIn(run invocation) *operationstore.Store { return run.store.(*operationstore.Store) }

func settleDone(t *testing.T, h *harness, run invocation, id string) {
	t.Helper()
	ctx := context.Background()
	store := storeIn(run)
	number, err := store.StartAttempt(ctx, run.operation.ID, id, h.service.ranUnder(frozenBlock(t, run, id)))
	if err != nil {
		t.Fatalf("the start of %s: %+v", id, diagnostics.Of(err))
	}
	if err := store.CompleteAttempt(ctx, run.operation.ID, id, number, reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone, nil); err != nil {
		t.Fatalf("the completion of %s: %+v", id, diagnostics.Of(err))
	}
}

func TestAStartWithAnUnsettledDependencyIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("apply", func(t *testing.T) {
		t.Parallel()
		h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("base"), dependent("install", "base")})
		h.capability.outcomeFor = map[string]Result{"base": {Outcome: reconciliation.OutcomeFailed}}
		if _, err := apply(h); err == nil {
			t.Fatal("an apply whose first block failed completed")
		}
		run := unsettledRun(t, h)
		install := frozenBlock(t, run, "install")
		if _, err := h.service.startAttempt(ctx, run, install); firstCode(err) != "engine.dependency-unsettled" {
			t.Fatalf("a start over a failed dependency = %+v", diagnostics.Of(err))
		}
		requireUnstarted(t, run, "install", reconciliation.BlockPending, 0)
		settleDone(t, h, run, "base")
		if number, err := h.service.startAttempt(ctx, run, install); err != nil || number != 1 {
			t.Fatalf("a start once its dependency is done = %d, %+v", number, diagnostics.Of(err))
		}
	})
	t.Run("destroy", func(t *testing.T) {
		t.Parallel()
		h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("base"), dependent("install", "base")})
		if result, err := apply(h); err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
			t.Fatalf("the apply = %+v, %+v", result, diagnostics.Of(err))
		}
		h.capability.mutex.Lock()
		h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
		h.capability.mutex.Unlock()
		if _, err := destroy(h); err == nil {
			t.Fatal("a destroy whose first removal failed completed")
		}
		run := unsettledRun(t, h)
		if run.operation.Verb != reconciliation.Destroy {
			t.Fatalf("the current operation is a %s", run.operation.Verb)
		}
		var first, second reconciliation.Block
		for _, block := range run.plan.Blocks {
			for _, dependency := range block.Dependencies {
				if _, frozen := run.plan.Block(dependency); frozen {
					first, second = frozenBlock(t, run, dependency), block
				}
			}
		}
		if second.ID == "" {
			t.Fatal("the removal plan holds no frozen dependency")
		}
		record, err := run.store.Block(ctx, run.operation.ID, first.ID)
		if err != nil || record.State == reconciliation.BlockDone {
			t.Fatalf("the first removal %s reads %+v, %v", first.ID, record, err)
		}
		if _, err := h.service.startAttempt(ctx, run, second); firstCode(err) != "engine.dependency-unsettled" {
			t.Fatalf("a removal over an unsettled removal = %+v", diagnostics.Of(err))
		}
		requireUnstarted(t, run, second.ID, reconciliation.BlockPending, 0)
		if record.State == reconciliation.BlockFailed {
			settleDone(t, h, run, first.ID)
		} else {
			t.Fatalf("the first removal reads %s, not failed", record.State)
		}
		if number, err := h.service.startAttempt(ctx, run, second); err != nil || number != 1 {
			t.Fatalf("a removal once its dependency is done = %d, %+v", number, diagnostics.Of(err))
		}
	})
}

func TestAStartOfADoneOrRunningBlockIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("base"), dependent("install", "base")})
	h.capability.outcomeFor = map[string]Result{"install": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := apply(h); err == nil {
		t.Fatal("an apply whose second block failed completed")
	}
	run := unsettledRun(t, h)
	if _, err := h.service.startAttempt(ctx, run, frozenBlock(t, run, "base")); firstCode(err) != "engine.dependency-unsettled" {
		t.Fatalf("a start of a done block = %+v", diagnostics.Of(err))
	}
	requireUnstarted(t, run, "base", reconciliation.BlockDone, 1)
	install := frozenBlock(t, run, "install")
	if number, err := h.service.startAttempt(ctx, run, install); err != nil || number != 2 {
		t.Fatalf("the retry of a failed block = %d, %+v", number, diagnostics.Of(err))
	}
	if _, err := h.service.startAttempt(ctx, run, install); firstCode(err) != "engine.dependency-unsettled" {
		t.Fatalf("a start of a running block = %+v", diagnostics.Of(err))
	}
	requireUnstarted(t, run, "install", reconciliation.BlockRunning, 2)

	adopting := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("base"), dependent("install", "base")})
	adopting.capability.outcomeFor = map[string]Result{"install": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := apply(adopting); err == nil {
		t.Fatal("an apply whose second block failed completed")
	}
	run = unsettledRun(t, adopting)
	state := path.Join(run.operation.ID, "blocks", "install", "state.json")
	adopting.workspace.area.mutex.Lock()
	failed := adopting.workspace.area.files[state]
	adopting.workspace.area.mutex.Unlock()
	if number, err := adopting.service.startAttempt(ctx, run, frozenBlock(t, run, "install")); err != nil || number != 2 {
		t.Fatalf("the retry = %d, %+v", number, diagnostics.Of(err))
	}
	adopting.workspace.area.mutex.Lock()
	adopting.workspace.area.files[state] = failed
	adopting.workspace.area.mutex.Unlock()
	run.store = storeOf(adopting)
	if number, err := adopting.service.startAttempt(ctx, run, frozenBlock(t, run, "install")); err != nil || number != 2 {
		t.Fatalf("a start that adopts an interrupted one = %d, %+v", number, diagnostics.Of(err))
	}
}

func TestAnUnreadableDependencyRecordStartsNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("base"), dependent("install", "base")})
	h.capability.outcomeFor = map[string]Result{"base": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := apply(h); err == nil {
		t.Fatal("an apply whose first block failed completed")
	}
	run := unsettledRun(t, h)
	settleDone(t, h, run, "base")
	run.store = storeOf(h)
	read := "read " + path.Join(run.operation.ID, "blocks", "base", "state.json")
	h.workspace.area.mutex.Lock()
	h.workspace.area.fail[read] = &os.PathError{Op: "read", Path: "/var/lib/private-path", Err: syscall.EIO}
	h.workspace.area.mutex.Unlock()
	_, err := h.service.startAttempt(ctx, run, frozenBlock(t, run, "install"))
	h.workspace.area.mutex.Lock()
	delete(h.workspace.area.fail, read)
	h.workspace.area.mutex.Unlock()
	if !errors.Is(err, syscall.EIO) {
		t.Fatalf("the read fault on the dependency record never fired: %v", err)
	}
	if firstCode(err) != "" {
		t.Fatalf("a start over an unreadable dependency record was judged: %+v", diagnostics.Of(err))
	}
	requireUnstarted(t, run, "install", reconciliation.BlockPending, 0)
}

func noUnsettledStart(t *testing.T, err error) {
	t.Helper()
	for _, reported := range diagnostics.Of(err) {
		if reported.Code == "engine.dependency-unsettled" {
			t.Fatalf("a start the scheduler admitted was refused by the start guard: %+v", reported)
		}
	}
}

func TestAPreStopStepStartsFirstUnderTheStartGuard(t *testing.T) {
	t.Parallel()
	h, _ := preStopHarness(t, false)
	completeApply(t, h)
	h.capability.quiescence = map[string]Quiescence{"machine": {State: Quiescent}}
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 4 })
	result, err := destroy(h)
	noUnsettledStart(t, err)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the destroy = %+v, %+v", result, diagnostics.Of(err))
	}
	if !slices.Equal(h.capability.destroys, []string{"installation", "storage", "machine", "host"}) {
		t.Fatalf("the removals ran in the order %v", h.capability.destroys)
	}
}

func TestADeferredStopGroupStartsItsGateThenItsQuiescentDependents(t *testing.T) {
	t.Parallel()
	h, m := managedGateHarness(t)
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 4 })
	err := destroyWith(h)
	noUnsettledStart(t, err)
	if err != nil {
		t.Fatalf("the destroy = %+v", diagnostics.Of(err))
	}
	if state := blockState(t, h, "gate-managed"); state != reconciliation.BlockDone || len(m.destroys) == 0 {
		t.Fatalf("the stop step reads %s and the Machine removals ran %v", state, m.destroys)
	}
}
