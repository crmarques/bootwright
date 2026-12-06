package lifecycle

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

const borrowingImplementation = "os-package-tree-v1"

type servingDouble struct{ *testCapability }

func (servingDouble) Contract() capability.Contract {
	return capability.Contract{Role: capability.RunsOnHost, EntryPower: capability.EntryRunning, ServesDependants: true}
}

type borrowingDouble struct{ *testCapability }

func (borrowingDouble) Plan(context.Context, PlanInput) (CapabilityPlan, error) {
	return CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}, nil
}

type servingResolver struct{ serving, borrowing Capability }

func (servingResolver) Agree() error { return nil }

func (servingResolver) Bindings() []CapabilityBinding {
	return []CapabilityBinding{
		{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"},
		{Kind: "ArtifactServer", Implementation: borrowingImplementation},
	}
}

func (r servingResolver) Resolve(kind, implementation string) (Capability, bool) {
	switch {
	case kind != "ArtifactServer":
		return nil, false
	case implementation == borrowingImplementation:
		return r.borrowing, true
	case implementation == "artifact-server-nginx-v1":
		return r.serving, true
	}
	return nil, false
}

// servingHarness plans one served artifact server and borrowers that depend
// on it; only the server's binding declares it serves dependants.
func servingHarness(t *testing.T, borrowers int) *harness {
	t.Helper()
	definitions := []reconciliation.BlockDefinition{definition("server")}
	for index := range borrowers {
		borrower := dependent("install-"+strconv.Itoa(index), "server")
		borrower.Implementation = borrowingImplementation
		definitions = append(definitions, borrower)
	}
	h := newPlannedHarness(t, definitions)
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = servingResolver{serving: servingDouble{h.capability}, borrowing: borrowingDouble{h.capability}}
	})
	return h
}

func observedServer(h *harness) int {
	h.capability.mutex.Lock()
	defer h.capability.mutex.Unlock()
	return occurrences(h.capability.calls, "observe:server")
}

func TestADoneServingStepThatStoppedRefusesItsDependentBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := servingHarness(t, 1)
	h.capability.outcomeFor = map[string]Result{"install-0": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := apply(h); err == nil {
		t.Fatal("an apply whose borrowing step failed completed")
	}
	run := unsettledRun(t, h)
	server, err := run.store.Block(ctx, run.operation.ID, "server")
	if err != nil || server.State != reconciliation.BlockDone {
		t.Fatalf("the server reads %+v, %v", server, err)
	}
	resetCalls(h, reconciliation.EffectPartial)
	result, err := apply(h)
	reported := diagnostics.Of(err)
	if firstCode(err) != "apply.serving-unready" || result == nil {
		t.Fatalf("a continuation over a server that stopped = %+v, %+v", result, reported)
	}
	if !strings.Contains(reported[0].Message, "ArtifactServer/server") || !strings.Contains(reported[0].Message, "install-0") || !strings.Contains(reported[0].Message, "partial") ||
		!strings.Contains(reported[0].Remediation, "repair ArtifactServer/server") || !strings.Contains(reported[0].Remediation, "apply --context "+testContextName) {
		t.Fatalf("the refusal names %+v", reported[0])
	}
	h.capability.mutex.Lock()
	calls := append([]string(nil), h.capability.calls...)
	h.capability.mutex.Unlock()
	if strings.Join(calls, " ") != "observe:server" {
		t.Fatalf("the continuation ran %v, want the server's observation alone", calls)
	}
	requireUnstarted(t, run, "install-0", reconciliation.BlockFailed, 1)
	after, err := run.store.Block(ctx, run.operation.ID, "server")
	if err != nil || after != server {
		t.Fatalf("the re-proof moved the server's record to %+v, %v", after, err)
	}
	if _, found, err := storeIn(run).LastResolution(ctx, run.operation.ID, "server", server.Attempts); err != nil || found {
		t.Fatalf("the re-proof recorded a resolution of the server: %t, %v", found, err)
	}
}

func TestOneReadinessRunPerServingBlockPerInvocation(t *testing.T) {
	t.Parallel()
	h := servingHarness(t, 14)
	h.capability.outcomeFor = map[string]Result{"install-0": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := apply(h); err == nil {
		t.Fatal("an apply whose borrowing step failed completed")
	}
	resetCalls(h, reconciliation.EffectCompleted)
	h.capability.mutex.Lock()
	for range 13 {
		h.capability.observations = append(h.capability.observations, Observation{Effect: reconciliation.EffectCompleted})
	}
	h.capability.mutex.Unlock()
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 4 })
	if result, err := apply(h); err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the continuation = %+v, %+v", result, diagnostics.Of(err))
	}
	if got := observedServer(h); got != 1 {
		t.Fatalf("the continuation re-proved the server %d times, want once", got)
	}
}

func TestAServingStepDoneInThisInvocationIsNotReproved(t *testing.T) {
	t.Parallel()
	h := servingHarness(t, 2)
	if result, err := apply(h); err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the apply = %+v, %+v", result, diagnostics.Of(err))
	}
	if got := observedServer(h); got != 0 {
		t.Fatalf("a fresh apply re-proved the server it completed %d times", got)
	}
}

func TestADestroyAndAResolutionRunNoReadinessReproof(t *testing.T) {
	t.Parallel()
	h := servingHarness(t, 1)
	h.capability.outcomeFor = map[string]Result{"install-0": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := apply(h); err == nil {
		t.Fatal("an apply whose borrowing step was left unknown completed")
	}
	resetCalls(h, reconciliation.EffectCompleted)
	if result, err := apply(h); err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the observing continuation = %+v, %+v", result, diagnostics.Of(err))
	}
	if got := observedServer(h); got != 0 {
		t.Fatalf("a continuation that only observed its borrowing step re-proved the server %d times", got)
	}
	resetCalls(h, reconciliation.EffectPartial)
	if err := destroyWith(h); err != nil {
		t.Fatalf("the destroy = %+v", diagnostics.Of(err))
	}
	if got := observedServer(h); got != 0 {
		t.Fatalf("a destroy re-proved the server %d times", got)
	}
}
