package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type leasingCapability struct{ *testCapability }

func (leasingCapability) RemoteLeases(reconciliation.Block) bool { return true }

func unprovedApply(t *testing.T, h *harness) {
	t.Helper()
	h.capability.outcomeFor = map[string]Result{"alpha": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unproved operation succeeded")
	}
	h.capability.outcomeFor = nil
}

func inFlightFailure(t *testing.T, h *harness, want string) {
	t.Helper()
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err == nil || result == nil || result.Receipt.State == string(reconciliation.OperationDone) {
		t.Fatalf("the resolving apply = %+v (%v), want it stopped on the run still in flight", result, err)
	}
	if !slices.Equal(h.capability.applies, []string{"alpha"}) {
		t.Fatalf("attempted %v, want no retry while the run may still be in flight", h.capability.applies)
	}
	if !slices.ContainsFunc(diagnostics.Of(err), func(entry diagnostics.Diagnostic) bool {
		return entry.Code == engineOutcomeUnknown.Code && strings.Contains(entry.Message, want) && strings.Contains(entry.Message, "still in flight")
	}) {
		t.Fatalf("the resolving apply reported %+v, want %q still in flight", diagnostics.Of(err), want)
	}
	if !slices.ContainsFunc(result.Blocks, func(block BlockResult) bool {
		return block.ID == "alpha" && block.State == string(reconciliation.BlockUnknown)
	}) {
		t.Fatalf("blocks = %+v, want alpha left unknown", result.Blocks)
	}
}

func settlesAfterRelease(t *testing.T, h *harness) {
	t.Helper()
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}}
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || result == nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the apply after release = %+v (%v), want the partial residue retried and done", result, err)
	}
	if !slices.Equal(h.capability.applies, []string{"alpha", "alpha", "bravo"}) {
		t.Fatalf("attempted %v, want alpha retried before bravo once the lease is free", h.capability.applies)
	}
}

// Residue a remote worker may still be writing is never settled as partial:
// a capability declaring remote leases whose reading finds one held leaves the
// block unknown with the run in flight, and this invocation retries nothing.
// Once the lease is free the same residue resolves partial and is retried.
func TestOwnedResidueWithAHeldLeaseStaysUnknownInFlightAndResolvesPartialAfterRelease(t *testing.T) {
	t.Parallel()
	held := &UnknownCause{Kind: UnknownInFlight, Subject: "a remote worker of ArtifactServer/alpha", Host: "node-1"}
	for name, reading := range map[string]Observation{
		"a partial reading beside the held lease": {Effect: reconciliation.EffectPartial, Unknown: held},
		"an unknown reading of the held lease":    {Effect: reconciliation.EffectUnknown, Unknown: held},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := scheduled(t, 4, definition("alpha"), dependent("bravo", "alpha"))
			h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: leasingCapability{h.capability}} })
			unprovedApply(t, h)
			h.capability.observations = []Observation{reading}
			inFlightFailure(t, h, "a remote worker of ArtifactServer/alpha on node-1")
			settlesAfterRelease(t, h)
		})
	}
}

// The local execute tree and the native task intent are proved by the
// engine's hook: one that cannot prove the run stopped keeps the residue
// unknown with the proof it lacked, whatever the capability read.
func TestAResidueWhoseRunTheHookCannotProveStoppedStaysUnknownInFlight(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, definition("alpha"), dependent("bravo", "alpha"))
	running := true
	h.reconfigure(func(c *TestConfig) {
		c.Options.RunStopped = func(_ context.Context, operation operationstore.Operation, block reconciliation.Block, attempt int) (bool, string) {
			if block.ID != "alpha" || attempt != 1 || operation.Verb != reconciliation.Apply {
				t.Errorf("the hook was asked about %s attempt %d of a %s", block.ID, attempt, operation.Verb)
			}
			return !running, "the local execute tree of alpha"
		}
	})
	unprovedApply(t, h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}}
	inFlightFailure(t, h, "the local execute tree of alpha")
	running = false
	settlesAfterRelease(t, h)
}

// A foreign or unanswered cause a capability reported is not replaced by the
// in-flight one: the block stays unknown, and the operator reads its own cause.
func TestAResidueInFlightKeepsTheCapabilitysOwnCause(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, definition("alpha"), dependent("bravo", "alpha"))
	h.reconfigure(func(c *TestConfig) {
		c.Options.RunStopped = func(context.Context, operationstore.Operation, reconciliation.Block, int) (bool, string) {
			return false, "the local execute tree of alpha"
		}
	})
	unprovedApply(t, h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial, Unknown: &UnknownCause{Kind: UnknownForeign, Subject: "ArtifactServer/alpha"}}}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if !slices.ContainsFunc(diagnostics.Of(err), func(entry diagnostics.Diagnostic) bool {
		return entry.Code == engineOutcomeUnknown.Code && strings.Contains(entry.Message, "held by an owner other than this block")
	}) || !slices.Equal(h.capability.applies, []string{"alpha"}) {
		t.Fatalf("the resolving apply reported %+v after %v, want the foreign cause and no retry", diagnostics.Of(err), h.capability.applies)
	}
}

func TestTheRemoteRunActiveStopLeavesItsAttemptUnknown(t *testing.T) {
	t.Parallel()
	if got := AttemptOutcome(RemoteRunActive.Fail("held", "")); got != reconciliation.OutcomeUnknown || RemoteRunActive.Certainty != diagnostics.CertaintyUnproved {
		t.Fatalf("a held lease leaves its attempt %s", got)
	}
}

func TestFreshDestroyRetainsAnInFlightApplyObservation(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 1, definition("alpha"), dependent("bravo", "alpha"))
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: leasingCapability{h.capability}} })
	unprovedApply(t, h)
	h.capability.observations = []Observation{
		{Effect: reconciliation.EffectUnknown, Unknown: &UnknownCause{Kind: UnknownInFlight, Subject: "the native OSD intent"}},
		{Effect: reconciliation.EffectPartial},
	}
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if !slices.ContainsFunc(diagnostics.Of(err), func(entry diagnostics.Diagnostic) bool {
		return entry.Code == engineOutcomeUnknown.Code && strings.Contains(entry.Message, "the native OSD intent")
	}) || len(h.capability.destroys) != 0 || !slices.Equal(h.capability.observes, []string{"alpha"}) {
		t.Fatalf("destroy reported %+v after observations %v and removals %v", diagnostics.Of(err), h.capability.observes, h.capability.destroys)
	}
}

// With neither the hook nor the runner's job lock wired, nothing proves the
// run stopped: the residue stays unknown in flight and is not retried.
func TestAResidueWithNoStopProofStaysUnknownInFlight(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, definition("alpha"), dependent("bravo", "alpha"))
	config := h.service.config()
	config.Options.AdapterStopped = nil
	h.service = New(config.Workspace, config.Compiler, config.Binder, config.Host, config.Automation, config.Guard, config.Capabilities, config.Options)
	unprovedApply(t, h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}}
	inFlightFailure(t, h, "the run of alpha, which no proof shows stopped")
}

// The runner's job lock alone proves the run stopped once no adapter of the
// block holds it, and only for that context and block.
func TestTheJobLockProvesAResiduesRunStopped(t *testing.T) {
	t.Parallel()
	h := scheduled(t, 4, definition("alpha"), dependent("bravo", "alpha"))
	held := true
	h.reconfigure(func(c *TestConfig) {
		c.Options.AdapterStopped = func(contextName, block string) (bool, string) {
			if contextName != "lab" || block != "alpha" {
				t.Errorf("the job lock was asked about %s/%s", contextName, block)
			}
			return !held, "the lifecycle adapter of " + block
		}
	})
	unprovedApply(t, h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}}
	inFlightFailure(t, h, "the lifecycle adapter of alpha")
	held = false
	settlesAfterRelease(t, h)
}
