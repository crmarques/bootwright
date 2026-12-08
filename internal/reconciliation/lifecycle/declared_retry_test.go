package lifecycle

import (
	"context"
	"errors"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// declaredApply leaves the apply of install interrupted with an unknown
// outcome, its check reading nothing, and returns the operation a fresh
// destroy then resolves it in.
func declaredApply(t *testing.T) (*harness, string) {
	t.Helper()
	h := newHarness(t, "install")
	h.capability.unread = map[string]bool{"install": true}
	h.capability.outcomeFor = map[string]Result{"install": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("an unknown outcome completed")
	}
	interrupted, _ := currentRecord(t, h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown}, {Effect: reconciliation.EffectCompleted, Evidence: []byte(`{"read":"removal"}`)}}
	return h, interrupted.ID
}

// declaredInUse records the declared row on install and refuses the destroy
// at quiescence, before it registers, so the apply operation stays current.
func declaredInUse(t *testing.T, h *harness) {
	t.Helper()
	h.capability.quiescence = map[string]Quiescence{
		"install": {State: Live, Reason: "rhel-01 is running", Stop: "bootwright machine stop --name rhel-01"},
	}
	if _, err := destroy(h); firstCode(err) != "destroy.in-use" {
		t.Fatalf("destroy over a running machine = %+v", diagnostics.Of(err))
	}
}

func observedFirst(t *testing.T, h *harness, want []string) {
	t.Helper()
	h.capability.mutex.Lock()
	defer h.capability.mutex.Unlock()
	if !slices.Equal(h.capability.calls, want) {
		t.Fatalf("calls = %v, want %v", h.capability.calls, want)
	}
	for _, execution := range h.capability.executions {
		if len(execution.PreviousEvidence) != 0 {
			t.Fatalf("the retried block was handed %s", execution.PreviousEvidence)
		}
	}
}

func resetCalls(h *harness, observed reconciliation.EffectState) {
	h.capability.mutex.Lock()
	defer h.capability.mutex.Unlock()
	h.capability.executions, h.capability.calls, h.capability.outcomeFor, h.capability.quiescence = nil, nil, nil, nil
	h.capability.observations = []Observation{{Effect: observed}}
}

// A declared block's retry waits for an observation of it that completes. A
// continuation killed inside that observation, one whose resolution log
// never opened, one whose completed observation never moved the block, and a
// destroy cut between the declared row and the block it moves each leave the
// block for the next apply to observe before any attempt.
// A declared row the store cannot read is observed too, and a block whose
// observation recorded nothing starts no attempt in that invocation.
func TestADeclaredRetryWaitsForAnObservationThatCompletes(t *testing.T) {
	t.Parallel()
	t.Run("killed", func(t *testing.T) {
		t.Parallel()
		h, interrupted := declaredApply(t)
		declaredInUse(t, h)
		ctx := context.Background()
		store := storeOf(h)
		attempt, err := store.Attempt(ctx, interrupted, "install", 1)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.StartResolution(ctx, interrupted, "install", 1, attempt.Build, false); err != nil {
			t.Fatal(err)
		}
		if record, err := store.Block(ctx, interrupted, "install"); err != nil || record.State != reconciliation.BlockFailed {
			t.Fatalf("the killed observation left %+v, %v", record, err)
		}
		resetCalls(h, reconciliation.EffectNoEffect)
		retried, err := apply(h)
		if err != nil || retried == nil || retried.Receipt.State != string(reconciliation.OperationDone) || retried.Receipt.Operation != interrupted {
			t.Fatalf("the continuing apply = %+v, %+v", retried, diagnostics.Of(err))
		}
		observedFirst(t, h, []string{"observe:install", "apply:install"})
	})
	t.Run("unlogged", func(t *testing.T) {
		t.Parallel()
		h, interrupted := declaredApply(t)
		declaredInUse(t, h)
		resetCalls(h, reconciliation.EffectNoEffect)
		unlogged := "append " + path.Join(interrupted, "blocks", "install", "attempt-000001-resolution-000002.jsonl")
		h.workspace.logArea.fail[unlogged] = errors.New("no space")
		if _, err := apply(h); firstCode(err) != "engine.log-unmaintained" {
			t.Fatalf("an apply whose observation log failed = %+v", diagnostics.Of(err))
		}
		observedFirst(t, h, nil)
		last, found, err := storeOf(h).LastResolution(context.Background(), interrupted, "install", 1)
		if err != nil || !found || last.Phase != "running" || last.Removal {
			t.Fatalf("the unlogged observation left %+v, %t, %v", last, found, err)
		}
		delete(h.workspace.logArea.fail, unlogged)
		retried, err := apply(h)
		if err != nil || retried == nil || retried.Receipt.State != string(reconciliation.OperationDone) || retried.Receipt.Operation != interrupted {
			t.Fatalf("the restored apply = %+v, %+v", retried, diagnostics.Of(err))
		}
		observedFirst(t, h, []string{"observe:install", "apply:install"})
	})
	t.Run("unpublished", func(t *testing.T) {
		t.Parallel()
		h, interrupted := declaredApply(t)
		unpublished := "replace " + path.Join(interrupted, "blocks", "install", "state.json")
		h.workspace.area.fail[unpublished] = errors.New("interrupted")
		if _, err := destroy(h); err == nil {
			t.Fatal("a destroy whose declared row never moved its block completed")
		}
		delete(h.workspace.area.fail, unpublished)
		ctx := context.Background()
		last, found, err := storeOf(h).LastResolution(ctx, interrupted, "install", 1)
		if err != nil || !found || !last.Removal || last.Phase != "observed" || last.Outcome != reconciliation.OutcomeFailed || last.Effect != reconciliation.EffectUnknown {
			t.Fatalf("the cut destroy left %+v, %t, %v", last, found, err)
		}
		if record, err := storeOf(h).Block(ctx, interrupted, "install"); err != nil || !unproved(record.State) {
			t.Fatalf("the cut destroy moved the block to %+v, %v", record, err)
		}
		resetCalls(h, reconciliation.EffectNoEffect)
		retried, err := apply(h)
		if err != nil || retried == nil || retried.Receipt.State != string(reconciliation.OperationDone) || retried.Receipt.Operation != interrupted {
			t.Fatalf("the continuing apply = %+v, %+v", retried, diagnostics.Of(err))
		}
		observedFirst(t, h, []string{"observe:install", "apply:install"})
	})
	t.Run("unmoved", func(t *testing.T) {
		t.Parallel()
		h, interrupted := declaredApply(t)
		declaredInUse(t, h)
		resetCalls(h, reconciliation.EffectCompleted)
		unmoved := "replace " + path.Join(interrupted, "blocks", "install", "state.json")
		h.workspace.area.fail[unmoved] = errors.New("interrupted")
		if _, err := apply(h); err == nil {
			t.Fatal("an apply whose observation never moved its block completed")
		}
		observedFirst(t, h, []string{"observe:install"})
		delete(h.workspace.area.fail, unmoved)
		ctx := context.Background()
		last, found, err := storeOf(h).LastResolution(ctx, interrupted, "install", 1)
		if err != nil || !found || last.Phase != "observed" || last.Effect != reconciliation.EffectCompleted {
			t.Fatalf("the unmoved observation left %+v, %t, %v", last, found, err)
		}
		if record, err := storeOf(h).Block(ctx, interrupted, "install"); err != nil || record.State != reconciliation.BlockFailed {
			t.Fatalf("the unmoved observation moved the block to %+v, %v", record, err)
		}
		resetCalls(h, reconciliation.EffectCompleted)
		retried, err := apply(h)
		if err != nil || retried == nil || retried.Receipt.State != string(reconciliation.OperationDone) || retried.Receipt.Operation != interrupted {
			t.Fatalf("the continuing apply = %+v, %+v", retried, diagnostics.Of(err))
		}
		observedFirst(t, h, []string{"observe:install"})
	})
	t.Run("unreadable", func(t *testing.T) {
		t.Parallel()
		h, interrupted := declaredApply(t)
		declaredInUse(t, h)
		resetCalls(h, reconciliation.EffectNoEffect)
		h.workspace.area.fail["read "+path.Join(interrupted, "blocks", "install", "attempt-000001-resolution-000001.json")] = errors.New("input/output error")
		retried, err := apply(h)
		if err != nil || retried == nil || retried.Receipt.State != string(reconciliation.OperationDone) || retried.Receipt.Operation != interrupted {
			t.Fatalf("the continuing apply = %+v, %+v", retried, diagnostics.Of(err))
		}
		observedFirst(t, h, []string{"observe:install", "apply:install"})
	})
	t.Run("recorded nothing", func(t *testing.T) {
		t.Parallel()
		h, interrupted := declaredApply(t)
		declaredInUse(t, h)
		ctx := context.Background()
		store := storeOf(h)
		attempt, err := store.Attempt(ctx, interrupted, "install", 1)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.StartResolution(ctx, interrupted, "install", 1, attempt.Build, false); err != nil {
			t.Fatal(err)
		}
		resetCalls(h, reconciliation.EffectNoEffect)
		unlogged := "append " + path.Join(interrupted, "blocks", "install", "attempt-000001-resolution-000003.jsonl")
		h.workspace.logArea.fail[unlogged] = errors.New("no space")
		if _, err := apply(h); err == nil {
			t.Fatal("an apply whose observation recorded nothing completed")
		}
		observedFirst(t, h, nil)
	})
	t.Run("published then failed", func(t *testing.T) {
		t.Parallel()
		h, interrupted := declaredApply(t)
		state := path.Join(interrupted, "blocks", "install", "state.json")
		h.workspace.area.fail["replace "+state] = errors.New("interrupted")
		if _, err := destroy(h); err == nil {
			t.Fatal("a destroy whose declared row never moved its block completed")
		}
		delete(h.workspace.area.fail, "replace "+state)
		ctx := context.Background()
		if record, err := storeOf(h).Block(ctx, interrupted, "install"); err != nil || !unproved(record.State) {
			t.Fatalf("the cut destroy moved the block to %+v, %v", record, err)
		}
		resetCalls(h, reconciliation.EffectNoEffect)
		h.workspace.area.mutex.Lock()
		h.workspace.area.failAfter = map[string]error{"replace " + state: &os.PathError{Op: "fsync", Path: "/var/lib/private-path", Err: syscall.EIO}}
		h.workspace.area.mutex.Unlock()
		stopped, err := apply(h)
		h.workspace.area.mutex.Lock()
		_, armed := h.workspace.area.failAfter["replace "+state]
		h.workspace.area.mutex.Unlock()
		if armed {
			t.Fatal("the publish that lands and then fails never fired")
		}
		observedFirst(t, h, nil)
		if firstCode(err) != "engine.records-device" || stopped == nil || stopped.Receipt.State != string(reconciliation.OperationFailed) {
			t.Fatalf("an apply whose roll forward landed and then failed = %+v, %+v", stopped, diagnostics.Of(err))
		}
		if record, err := storeOf(h).Block(ctx, interrupted, "install"); err != nil || record.State != reconciliation.BlockFailed || record.Attempts != 1 {
			t.Fatalf("the stopped apply left the block %+v, %v", record, err)
		}
		retried, err := apply(h)
		if err != nil || retried == nil || retried.Receipt.State != string(reconciliation.OperationDone) || retried.Receipt.Operation != interrupted {
			t.Fatalf("the continuing apply = %+v, %+v", retried, diagnostics.Of(err))
		}
		observedFirst(t, h, []string{"observe:install", "apply:install"})
	})
	t.Run("published then failed untyped", func(t *testing.T) {
		t.Parallel()
		h, interrupted := declaredApply(t)
		state := path.Join(interrupted, "blocks", "install", "state.json")
		h.workspace.area.fail["replace "+state] = errors.New("interrupted")
		if _, err := destroy(h); err == nil {
			t.Fatal("a destroy whose declared row never moved its block completed")
		}
		delete(h.workspace.area.fail, "replace "+state)
		resetCalls(h, reconciliation.EffectNoEffect)
		h.workspace.area.mutex.Lock()
		h.workspace.area.failAfter = map[string]error{"replace " + state: errors.New("input/output error")}
		h.workspace.area.mutex.Unlock()
		stopped, err := apply(h)
		h.workspace.area.mutex.Lock()
		_, armed := h.workspace.area.failAfter["replace "+state]
		h.workspace.area.mutex.Unlock()
		if armed {
			t.Fatal("the publish that lands and then fails never fired")
		}
		observedFirst(t, h, nil)
		if firstCode(err) != "engine.escaped" || stopped == nil || stopped.Receipt.State != string(reconciliation.OperationFailed) {
			t.Fatalf("an apply whose roll forward landed and then failed untyped = %+v, %+v", stopped, diagnostics.Of(err))
		}
		for _, reported := range diagnostics.Of(err) {
			if reported.Code == "engine.start-unrecorded" || strings.Contains(reported.Message, "input/output") {
				t.Fatalf("the stop blames a start that was never attempted, or shows the failure's own words: %+v", reported)
			}
		}
	})
}

// An attempt of a block that still waits on an observation starts nothing,
// whoever asks for it: the one place attempts start reads the records itself.
func TestNoAttemptStartsWhileItsBlockWaitsOnAnObservation(t *testing.T) {
	t.Parallel()
	h, interrupted := declaredApply(t)
	declaredInUse(t, h)
	ctx := context.Background()
	store := storeOf(h)
	operation, err := store.ReadOperation(ctx, interrupted)
	if err != nil {
		t.Fatal(err)
	}
	var block reconciliation.Block
	block.ID = "install"
	if _, err := h.service.startAttempt(ctx, invocation{store: store, operation: operation}, block); !errors.As(err, new(retryHeld)) {
		t.Fatalf("an attempt behind the declared row = %v", err)
	}
	if record, err := store.Block(ctx, interrupted, "install"); err != nil || record.State != reconciliation.BlockFailed || record.Attempts != 1 {
		t.Fatalf("the held attempt left the block %+v, %v", record, err)
	}
	operation.Verb = reconciliation.Destroy
	if retryUnobserved(ctx, store, operation, reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "install"}}) {
		t.Fatal("a destroy's own block waits on an observation")
	}
}

func TestAnApplyNamesTheStepThatLeftADeclaredBlockWaitingNotAStartItNeverMade(t *testing.T) {
	t.Parallel()
	h, interrupted := declaredApply(t)
	state := path.Join(interrupted, "blocks", "install", "state.json")
	h.workspace.area.fail["replace "+state] = errors.New("interrupted")
	if _, err := destroy(h); err == nil {
		t.Fatal("a destroy whose declared row never moved its block completed")
	}
	delete(h.workspace.area.fail, "replace "+state)
	resetCalls(h, reconciliation.EffectNoEffect)
	attempt := "read " + path.Join(interrupted, "blocks", "install", "attempt-000001.json")
	h.workspace.area.mutex.Lock()
	h.workspace.area.failAfter = map[string]error{"replace " + state: errors.New("input/output error")}
	h.workspace.area.fail[attempt] = errors.New("input/output error")
	h.workspace.area.mutex.Unlock()
	ctx, counter := counted(t, h)
	stopped, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if stopped == nil {
		t.Fatalf("the stopped apply returned no result: %+v", diagnostics.Of(err))
	}
	if firstCode(err) != "engine.escaped" {
		t.Fatalf("the stop = %+v", diagnostics.Of(err))
	}
	for _, reported := range diagnostics.Of(err) {
		if reported.Code == "engine.start-unrecorded" {
			t.Fatalf("the stop blames a start that was never made: %+v", reported)
		}
	}
	if starts := counter.count("install"); starts != 0 || ctx.Err() != nil {
		t.Fatalf("install was started %d times while it waited on an observation (%v)", starts, ctx.Err())
	}
	observedFirst(t, h, nil)
	if record, err := storeOf(h).Block(context.Background(), interrupted, "install"); err != nil || record.State != reconciliation.BlockFailed || record.Attempts != 1 {
		t.Fatalf("the stopped apply left the block %+v, %v", record, err)
	}
}

func TestAHeldRetryNamesTheUnreadableObservationRecordsNotARemovalsUnreadEffect(t *testing.T) {
	t.Parallel()
	command := "bootwright apply --context " + testContextName
	waiting := diagnostics.Of(retryHeld{block: "install"}.stop("install", command))
	unreadable := diagnostics.Of(retryHeld{block: "install", unreadable: true}.stop("install", command))
	if len(waiting) != 1 || waiting[0].Code != engineOutcomeUnknown.Code || !strings.Contains(waiting[0].Message, "recorded its effect unread") || !strings.HasSuffix(waiting[0].Remediation, "repeat "+command+" to observe it again") {
		t.Fatalf("the stop of a block waiting on an observation = %+v", waiting)
	}
	if len(unreadable) != 1 || unreadable[0].Code != engineOutcomeUnknown.Code || !strings.Contains(unreadable[0].Message, "could not read the records of its observation") || strings.Contains(unreadable[0].Message, "recorded its effect unread") || !strings.HasSuffix(unreadable[0].Remediation, "repeat "+command+" to observe it again") {
		t.Fatalf("the stop of a block whose observation records cannot be read = %+v", unreadable)
	}
}

func TestAnAttemptStartedWhileTheObservationRecordsAreUnreadableIsHeldAsUnreadable(t *testing.T) {
	t.Parallel()
	h, interrupted := declaredApply(t)
	declaredInUse(t, h)
	store := storeOf(h)
	operation, err := store.ReadOperation(context.Background(), interrupted)
	if err != nil {
		t.Fatal(err)
	}
	var block reconciliation.Block
	block.ID = "install"
	run := invocation{store: store, operation: operation}
	var held retryHeld
	if _, err := h.service.startAttempt(context.Background(), run, block); !errors.As(err, &held) || held.unreadable {
		t.Fatalf("an attempt behind the declared row = %v, unreadable %v", err, held.unreadable)
	}
	h.workspace.area.fail["read "+path.Join(interrupted, "blocks", "install", "state.json")] = errors.New("input/output error")
	if _, err := h.service.startAttempt(context.Background(), run, block); !errors.As(err, &held) || !held.unreadable {
		t.Fatalf("an attempt whose block record cannot be read = %v, unreadable %v", err, held.unreadable)
	}
}
