package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func rejecting(h *harness) *atomic.Bool {
	rejected := &atomic.Bool{}
	rejected.Store(true)
	h.capability.rejects = func(reconciliation.Block, reconciliation.Verb, json.RawMessage) error {
		if rejected.Load() {
			return errors.New("the evidence names another target")
		}
		return nil
	}
	return rejected
}

func recordedAttempts(t *testing.T, h *harness, block string) []operationstore.Attempt {
	t.Helper()
	ctx := context.Background()
	store := recordsOf(h)
	index, err := store.Index(ctx)
	if err != nil {
		t.Fatal(err)
	}
	record, err := store.Block(ctx, index.Current, block)
	if err != nil {
		t.Fatal(err)
	}
	var attempts []operationstore.Attempt
	for number := 1; number <= record.Attempts; number++ {
		attempt, err := store.Attempt(ctx, index.Current, block, number)
		if err != nil {
			t.Fatal(err)
		}
		attempts = append(attempts, attempt)
		resolution, found, err := store.LastResolution(ctx, index.Current, block, number)
		if err != nil {
			t.Fatal(err)
		}
		if found {
			attempts = append(attempts, resolution)
		}
	}
	return attempts
}

// A block that produces nothing and reports success with evidence its
// capability does not accept records the typed-failure row, keeps the bytes
// it reported, and is retried by the next apply with no observation first.
func TestARejectedReceiptRecordsUnknownAndFailedAndIsRetried(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	rejected := rejecting(h)
	settled := Result{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`)}
	h.capability.outcomes = []Result{settled, settled}
	_, err := apply(h)
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "engine.evidence-rejected" {
		t.Fatalf("a rejected receipt = %v", err)
	}
	attempts := recordedAttempts(t, h, "install")
	if len(attempts) != 1 || attempts[0].Outcome != reconciliation.OutcomeFailed || attempts[0].Effect != reconciliation.EffectUnknown || string(attempts[0].Evidence) != `{"ok":true}` {
		t.Fatalf("the rejected attempt recorded %+v", attempts)
	}
	if state := blockState(t, h, "install"); state != reconciliation.BlockFailed {
		t.Fatalf("block %s after a rejected receipt", state)
	}
	rejected.Store(false)
	if _, err := apply(h); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(h.capability.observes) != 0 || len(recordedAttempts(t, h, "install")) != 2 || blockState(t, h, "install") != reconciliation.BlockDone {
		t.Fatalf("the retry observed %v, recorded %+v", h.capability.observes, recordedAttempts(t, h, "install"))
	}
}

// A block that produces material and reports success with evidence its
// capability does not accept records its outcome and effect unknown, offers
// custody nothing, and the next apply observes it before any retry, so the
// observation recaptures what a blind retry could not make again.
func TestARejectedReceiptOfAProducerIsObservedNotRetried(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	rejected := rejecting(h)
	h.capability.outcomes = []Result{changedWithKubeconfig(), changedWithKubeconfig()}
	_, err := apply(h)
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Code != "engine.evidence-rejected" {
		t.Fatalf("a rejected receipt = %v", err)
	}
	attempts := recordedAttempts(t, h, "install")
	if len(attempts) != 1 || attempts[0].Outcome != reconciliation.OutcomeUnknown || attempts[0].Effect != reconciliation.EffectUnknown || string(attempts[0].Evidence) != `{"ok":true}` {
		t.Fatalf("the rejected attempt recorded %+v", attempts)
	}
	if state := blockState(t, h, "install"); state != reconciliation.BlockUnknown || len(kept(h)) != 0 {
		t.Fatalf("block %s and custody %v after a rejected receipt", state, kept(h))
	}
	rejected.Store(false)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`), Produced: producedKubeconfig()}}
	if _, err := apply(h); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(h.capability.observes) != 1 || len(h.capability.applies) != 1 || blockState(t, h, "install") != reconciliation.BlockDone || len(kept(h)) != 1 {
		t.Fatalf("the next apply observed %v, applied %v, custody %v", h.capability.observes, h.capability.applies, kept(h))
	}
}

// A rejection joins the error its run returned rather than replacing it.
func TestARejectedReceiptKeepsTheRunError(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	rejecting(h)
	runErr := errors.New("the run also warned")
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "install", Kind: "Machine", Object: "install"}}
	outcome, err := acceptedReceipt(h.capability, block, reconciliation.Apply, reconciliation.OutcomeChanged, &Result{Evidence: json.RawMessage(`{}`)}, runErr)
	if reported := diagnostics.Of(err); outcome != reconciliation.OutcomeFailed || !errors.Is(err, runErr) || len(reported) == 0 || reported[0].Code != "engine.evidence-rejected" {
		t.Fatalf("a rejection over a run error reads %s, %v", outcome, err)
	}
}

// A resolution whose observation reads completed with evidence its capability
// rejects leaves the block unknown, keeps the bytes and captures nothing.
func TestARejectedObservationStaysUnknown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("an unknown outcome completed")
	}
	rejected := rejecting(h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"other":true}`), Produced: producedKubeconfig()}}
	if _, err := apply(h); err == nil {
		t.Fatal("a rejected observation completed the block")
	}
	attempts := recordedAttempts(t, h, "install")
	last := attempts[len(attempts)-1]
	if last.Resolution == 0 || last.Effect != reconciliation.EffectUnknown || string(last.Evidence) != `{"other":true}` || blockState(t, h, "install") != reconciliation.BlockUnknown || len(kept(h)) != 0 {
		t.Fatalf("the rejected observation recorded %+v, block %s, custody %v", last, blockState(t, h, "install"), kept(h))
	}
	unknown := acceptedObservation(h.capability, reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "install", Kind: "Machine", Object: "install"}}, reconciliation.Apply,
		Observation{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{}`)}, nil)
	if unknown.Effect != reconciliation.EffectUnknown || unknown.Unknown == nil || unknown.Unknown.Kind != UnknownUndecodable {
		t.Fatalf("a rejected observation reads %+v", unknown)
	}
	rejected.Store(false)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`), Produced: producedKubeconfig()}}
	if _, err := apply(h); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if blockState(t, h, "install") != reconciliation.BlockDone || len(kept(h)) != 1 {
		t.Fatalf("block %s and custody %v after an accepted observation", blockState(t, h, "install"), kept(h))
	}
}

type producingCapability struct{ Capability }

func (producingCapability) Facts(reconciliation.Block) (Facts, error) {
	return Facts{Outputs: []ProducedOutput{{Name: "kubeconfig", Location: reconciliation.LocationController}}}, nil
}

func (producingCapability) Contract() capability.Contract {
	return capability.Contract{Outputs: []capability.Output{{Name: "kubeconfig", Identity: capability.IdentityEvidence}}}
}

// Capture stores material only on apply, so a producer's rejected destroy
// receipt records the typed-failure row and is retried, as any block's is.
func TestARejectedDestroyReceiptOfAProducerIsRetried(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "install")
	rejecting(h)
	producer := producingCapability{h.capability}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "install", Kind: "Machine", Object: "install"}}
	settled := &Result{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{}`)}
	if outcome, _ := acceptedReceipt(producer, block, reconciliation.Apply, reconciliation.OutcomeChanged, settled, nil); outcome != reconciliation.OutcomeUnknown {
		t.Fatalf("a producer's rejected apply receipt reads %s", outcome)
	}
	outcome, err := acceptedReceipt(producer, block, reconciliation.Destroy, reconciliation.OutcomeChanged, settled, nil)
	if reported := diagnostics.Of(err); outcome != reconciliation.OutcomeFailed || len(reported) == 0 || reported[0].Code != "engine.evidence-rejected" {
		t.Fatalf("a producer's rejected destroy receipt reads %s, %v", outcome, err)
	}
}
