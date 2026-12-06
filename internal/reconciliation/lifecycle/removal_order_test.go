package lifecycle

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func invertedOf(ids ...string) *[]string {
	inverted := append([]string{}, ids...)
	return &inverted
}

func frozenSteps(plan reconciliation.Plan) map[string]frozenStep {
	steps := map[string]frozenStep{}
	for _, block := range plan.Blocks {
		step := frozenStep{dependencies: block.Dependencies}
		if block.Inverse != nil {
			step.phase, step.inverted = block.Inverse.Phase, block.Inverse.Inverted
		}
		steps[block.ID] = step
	}
	return steps
}

func sameStep(a, b frozenStep) bool {
	return a.phase == b.phase && slices.Equal(a.dependencies, b.dependencies) && (a.inverted == nil) == (b.inverted == nil) && (a.inverted == nil || slices.Equal(*a.inverted, *b.inverted))
}

func TestARemovalFreezesItsPhasesAndTheOrderTheRunFollows(t *testing.T) {
	t.Parallel()
	h, capability := preStopHarness(t, false)
	completeApply(t, h)
	applied, _ := durableOperation(t, h)
	preview, err := RemovalPreview(context.Background(), testResolver{capability: capability}, frozenPlan(t, h, applied.ID), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]frozenStep{
		"storage":      {dependencies: []string{"gate-pre-stop"}, inverted: invertedOf()},
		"installation": {phase: reconciliation.PhasePreStop, dependencies: []string{}, inverted: invertedOf("storage")},
		"machine":      {phase: reconciliation.PhaseDeferredStop, dependencies: []string{"storage"}, inverted: invertedOf("installation")},
		"host":         {dependencies: []string{"machine"}},
	}
	got := frozenSteps(preview.Plan)
	for _, step := range steps(preview.Plan, nil) {
		if step.Phase != got[step.ID].phase {
			t.Errorf("the preview reports %s phase %q, want %q", step.ID, step.Phase, got[step.ID].phase)
		}
	}
	for id, step := range want {
		if !sameStep(got[id], step) {
			t.Errorf("the removal froze %s as %+v (inverted %v), want %+v (inverted %v)", id, got[id], got[id].inverted, step, step.inverted)
		}
	}
	graph := removalGraph(preview.Plan)
	for _, block := range graph.Blocks {
		if want := map[string][]string{"storage": {}, "installation": {"storage"}, "machine": {"installation"}, "host": {"machine"}}[block.ID]; !slices.Equal(block.Dependencies, want) {
			t.Errorf("the restored graph orders %s after %v, want %v", block.ID, block.Dependencies, want)
		}
	}
	if ids := planIDs(graph); !slices.Equal(ids, []string{"storage", "installation", "machine", "host"}) {
		t.Errorf("the restored graph is ordered %v", ids)
	}
}

func TestAContinuationWithAMovedPhaseRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		move  func(*onlineTestCapability, *harness)
		named string
	}{
		"a step this build no longer removes before the stop": {func(c *onlineTestCapability, _ *harness) { c.preStop = map[string]bool{} }, "installation"},
		"a step this build removes online":                    {func(c *onlineTestCapability, _ *harness) { c.online = map[string]bool{"storage": true} }, "storage"},
		"a step whose replay this build calls safe": {func(c *onlineTestCapability, h *harness) {
			h.reconfigure(func(cfg *TestConfig) {
				cfg.Capabilities = testResolver{capability: replaySafePhases{c}}
			})
		}, "storage"},
	} {
		t.Run(name, func(t *testing.T) {
			h, capability := preStopHarness(t, false)
			completeApply(t, h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			requireFired(t, func() error { _, err := destroy(h); return err }())
			registered, _ := durableOperation(t, h)
			if registered.Verb != reconciliation.Destroy {
				t.Fatalf("seeded operation = %+v", registered)
			}
			test.move(capability, h)
			calls := len(h.capability.calls)
			_, err := destroy(h)
			if firstCode(err) != "destroy.inverse-moved" || len(h.capability.calls) != calls {
				t.Fatalf("a moved phase = %v after calls %v (%v)", diagnostics.Of(err), h.capability.calls[calls:], err)
			}
			if reported := diagnostics.Of(err)[0]; !strings.Contains(reported.Message, test.named) || !strings.Contains(reported.Remediation, registered.ID) {
				t.Fatalf("refusal = %+v, want the step %s and the removal named", reported, test.named)
			}
			if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName}); firstCode(err) != "destroy.inverse-moved" {
				t.Fatalf("the preview of a moved phase = %v", diagnostics.Of(err))
			}
			if after, _ := durableOperation(t, h); after.ID != registered.ID || after.State != registered.State {
				t.Fatalf("the refusal changed the removal from %+v to %+v", registered, after)
			}
		})
	}
}

func TestStatusAndApplyNameNoContinuationThatAMovedPhaseRefuses(t *testing.T) {
	t.Parallel()
	for name, move := range map[string]func(*onlineTestCapability, *harness){
		"a step this build no longer removes before the stop": func(c *onlineTestCapability, _ *harness) { c.preStop = map[string]bool{} },
		"a step whose replay this build calls safe": func(c *onlineTestCapability, h *harness) {
			h.reconfigure(func(cfg *TestConfig) { cfg.Capabilities = testResolver{capability: replaySafePhases{c}} })
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, capability := preStopHarness(t, false)
			completeApply(t, h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			requireFired(t, func() error { _, err := destroy(h); return err }())
			registered, _ := durableOperation(t, h)
			move(capability, h)
			status, err := h.service.Status(context.Background(), StatusRequest{ContextName: testContextName})
			if err != nil || status.Lifecycle == nil || status.Lifecycle.Operation != registered.ID {
				t.Fatalf("status = %+v (%v)", status, err)
			}
			if offered := slices.IndexFunc(status.NextSteps, func(step string) bool { return strings.HasPrefix(step, "bootwright destroy") }); offered >= 0 {
				t.Fatalf("status offers %q for a removal that destroy refuses as moved", status.NextSteps[offered])
			}
			_, refused := destroy(h)
			_, err = apply(h)
			if firstCode(refused) != "destroy.inverse-moved" || firstCode(err) != "engine.other-verb-incomplete" {
				t.Fatalf("destroy = %v, apply = %v", diagnostics.Of(refused), diagnostics.Of(err))
			}
			if got, want := diagnostics.Of(err)[0].Remediation, diagnostics.Of(refused)[0].Remediation; got != want {
				t.Fatalf("apply names %q, destroy %q", got, want)
			}
		})
	}
}

type replaySafePhases struct{ *onlineTestCapability }

func (c replaySafePhases) Removal(ctx context.Context, block reconciliation.Block) (Removal, error) {
	removal, err := c.onlineTestCapability.Removal(ctx, block)
	removal.ReplaySafe = block.ID == "storage"
	return removal, err
}

func TestABlockDeclaringOnlineAndPreStopRemovalIsRefusedAtFreeze(t *testing.T) {
	t.Parallel()
	h, capability := preStopHarness(t, false)
	completeApply(t, h)
	applied, _ := durableOperation(t, h)
	capability.online = map[string]bool{"installation": true}
	if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName}); firstCode(err) != "engine.request-defect" || !strings.Contains(diagnostics.Of(err)[0].Message, "installation") {
		t.Fatalf("the preview of a step in both phases = %v", diagnostics.Of(err))
	}
	calls := len(h.capability.calls)
	if _, err := destroy(h); firstCode(err) != "engine.request-defect" || len(h.capability.calls) != calls {
		t.Fatalf("a destroy of a step in both phases = %v after calls %v", diagnostics.Of(err), h.capability.calls[calls:])
	}
	if after, _ := durableOperation(t, h); after.ID != applied.ID {
		t.Fatalf("the refusal registered %+v", after)
	}
}

func TestARemovalOverARemovalRestoresTheInvertedEdges(t *testing.T) {
	t.Parallel()
	h, capability := preStopHarness(t, false)
	completeApply(t, h)
	applied, _ := durableOperation(t, h)
	resolver := testResolver{capability: capability}
	fromApply, err := RemovalPreview(context.Background(), resolver, frozenPlan(t, h, applied.ID), nil)
	if err != nil {
		t.Fatal(err)
	}
	fromRemoval, err := RemovalPreview(context.Background(), resolver, fromApply.Plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := fromApply.Plan.Digest()
	if got, _ := fromRemoval.Plan.Digest(); got != want {
		t.Fatalf("the removal over a removal froze %+v, want %+v", frozenSteps(fromRemoval.Plan), frozenSteps(fromApply.Plan))
	}
}

func frozenReady(plan reconciliation.Plan, done map[string]bool) []string {
	var settled func(string) bool
	settled = func(id string) bool {
		block, _ := plan.Block(id)
		if !reconciliation.IsStopGate(block.BlockDefinition) {
			return done[id]
		}
		return !slices.ContainsFunc(block.Dependencies, func(dependency string) bool { return !settled(dependency) })
	}
	var ready []string
	for _, block := range plan.Blocks {
		if !reconciliation.IsStopGate(block.BlockDefinition) && !done[block.ID] && !slices.ContainsFunc(block.Dependencies, func(id string) bool { return !settled(id) }) {
			ready = append(ready, block.ID)
		}
	}
	slices.Sort(ready)
	return ready
}

func TestTheSchedulerFollowsOnlyTheFrozenRemovalGraph(t *testing.T) {
	t.Parallel()
	h, capability := onlineHarness(t, true)
	capability.preStop = map[string]bool{"installation": true}
	h.capability.outcomeFor = map[string]Result{"storage": changedWithKubeconfig()}
	completeApply(t, h)
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 8 })
	applied, _ := durableOperation(t, h)
	preview, err := RemovalPreview(context.Background(), testResolver{capability: capability}, frozenPlan(t, h, applied.ID), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(stopGates(preview.Plan)) == 0 {
		t.Fatalf("the removal froze no stop step: %v", planIDs(preview.Plan))
	}
	var mutex sync.Mutex
	held := map[string]chan struct{}{}
	h.capability.destroyHold = func(id string) {
		release := make(chan struct{})
		mutex.Lock()
		held[id] = release
		mutex.Unlock()
		<-release
	}
	running := func() []string {
		mutex.Lock()
		defer mutex.Unlock()
		return slices.Sorted(maps.Keys(held))
	}
	finished := make(chan error, 1)
	go func() { _, err := destroy(h); finished <- err }()
	done := map[string]bool{}
	for {
		want := frozenReady(preview.Plan, done)
		if len(want) == 0 {
			break
		}
		deadline := time.Now().Add(20 * time.Second)
		for len(running()) < len(want) && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond)
		if got := running(); !slices.Equal(got, want) {
			mutex.Lock()
			for _, release := range held {
				close(release)
			}
			held = map[string]chan struct{}{}
			mutex.Unlock()
			t.Fatalf("with %v done the removal runs %v, and its frozen plan makes ready %v", slices.Sorted(maps.Keys(done)), got, want)
		}
		next := want[0]
		mutex.Lock()
		close(held[next])
		delete(held, next)
		mutex.Unlock()
		done[next] = true
	}
	if err := <-finished; err != nil {
		t.Fatalf("the removal = %v", diagnostics.Of(err))
	}
}

func TestAStopStepThisBuildComputesDifferentlyRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	h, capability := preStopHarness(t, false)
	completeApply(t, h)
	applied, _ := durableOperation(t, h)
	preview, err := RemovalPreview(context.Background(), testResolver{capability: capability}, frozenPlan(t, h, applied.ID), nil)
	if err != nil {
		t.Fatal(err)
	}
	frozen := stopGates(preview.Plan)
	if len(frozen) != 1 || frozen[0].ID != "gate-pre-stop" || !slices.Equal(frozen[0].Dependencies, []string{"installation"}) {
		t.Fatalf("the removal froze the stop steps %+v", frozen)
	}
	computed := frozen[0].BlockDefinition
	if err := proveGates(preview.Plan, []reconciliation.BlockDefinition{computed}, "remedy"); err != nil {
		t.Fatalf("an unmoved stop step = %v", diagnostics.Of(err))
	}
	moved := map[string][]reconciliation.BlockDefinition{"no stop step": nil}
	later := computed
	later.Dependencies = []string{"installation", "storage"}
	moved["a stop step after more steps"] = []reconciliation.BlockDefinition{later}
	wider := computed
	wider.Request = []byte(`{"blocks":["host","machine"],"machines":["host","machine"]}`)
	moved["a stop step over more Machines"] = []reconciliation.BlockDefinition{wider}
	for name, gates := range moved {
		if err := proveGates(preview.Plan, gates, "remedy"); firstCode(err) != "destroy.inverse-moved" || !strings.Contains(diagnostics.Of(err)[0].Message, "stop step") {
			t.Errorf("%s = %v", name, diagnostics.Of(err))
		}
	}
}
