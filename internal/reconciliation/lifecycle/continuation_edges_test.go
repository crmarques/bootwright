package lifecycle

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// continuedUnderAnotherBuild fails an apply of alpha, beta and gamma at alpha,
// run one step at a time so beta and gamma never start, then gives the
// harness another build whose planning moves the edges reorder names.
func continuedUnderAnotherBuild(t *testing.T, frozen map[string][]string, reorder map[string][]string) *harness {
	t.Helper()
	var definitions []reconciliation.BlockDefinition
	for _, id := range []string{"alpha", "beta", "gamma"} {
		block := definition(id)
		block.Dependencies = frozen[id]
		definitions = append(definitions, block)
	}
	h := newPlannedHarness(t, definitions)
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 1 })
	failedApply(t, h)
	if !slices.Equal(h.capability.applies, []string{"alpha"}) {
		t.Fatalf("the failed apply ran %v, want only alpha", h.capability.applies)
	}
	h.reconfigure(func(c *TestConfig) { c.Automation = testAutomation{digest: strings.Repeat("9", 64)} })
	for index, block := range h.capability.definitions {
		if dependencies, moved := reorder[block.ID]; moved {
			h.capability.definitions[index].Dependencies = dependencies
		}
	}
	return h
}

// A continuation under another build whose plan orders the steps it has not
// started differently runs them in the merged order: the frozen order plus
// the fresh edges, kept in memory and never registered.
func TestAContinuationRunsMergedEdgesOverUnstartedSteps(t *testing.T) {
	t.Parallel()
	h := continuedUnderAnotherBuild(t, nil, map[string][]string{"beta": {"gamma"}})
	before := planDigest(t, h)
	preview, err := h.service.Plan(t.Context(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || len(preview.Steps) != 3 || !slices.Equal(preview.Steps[1].After, []int{3}) || preview.Steps[1].Wave <= preview.Steps[2].Wave || preview.Waves != 2 {
		t.Fatalf("the continuation's preview reads %+v (%v), want beta after gamma in the merged order", preview, err)
	}
	if _, err := apply(h); err != nil {
		t.Fatalf("the continuation refused: %v", err)
	}
	if want := []string{"alpha", "alpha", "gamma", "beta"}; !slices.Equal(h.capability.applies, want) {
		t.Fatalf("the continuation ran %v, want %v", h.capability.applies, want)
	}
	if after := planDigest(t, h); after != before {
		t.Fatalf("the continuation registered another plan: %s, was %s", after, before)
	}
}

// A fresh edge that, merged with the frozen order, makes a cycle refuses the
// continuation with engine.edges-moved before any effect.
func TestAContinuationRefusesEdgesMovedOnACycle(t *testing.T) {
	t.Parallel()
	h := continuedUnderAnotherBuild(t, map[string][]string{"beta": {"alpha"}, "gamma": {"beta"}}, map[string][]string{"beta": {"alpha", "gamma"}, "gamma": nil})
	requireEdgesMoved(t, h, "makes a cycle: ")
}

// A fresh edge that orders a started step after one that has not completed
// refuses the continuation with engine.edges-moved before any effect.
func TestAContinuationRefusesAFreshEdgeBeforeAStartedStep(t *testing.T) {
	t.Parallel()
	h := continuedUnderAnotherBuild(t, nil, map[string][]string{"alpha": {"beta"}})
	requireEdgesMoved(t, h, "orders the step alpha, which this operation started, after the step beta, which has not completed")
}

func requireEdgesMoved(t *testing.T, h *harness, message string) {
	t.Helper()
	before := untouchedOf(h)
	_, err := apply(h)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "engine.edges-moved" || !strings.Contains(reported[0].Message, message) ||
		!strings.Contains(reported[0].Remediation, "which registered this operation") {
		t.Fatalf("the continuation reported %+v (%v), want engine.edges-moved naming %q and the registering build", reported, err, message)
	}
	before.require(t, h)
}

func planDigest(t *testing.T, h *harness) string {
	t.Helper()
	operation, _ := durableOperation(t, h)
	return operation.ID + " " + operation.PlanDigest
}

// D-A3b-B1: the scheduler holds only the frozen exclusive keys, so a fresh key
// on unstarted steps is never merged: the continuation refuses
// engine.edges-moved rather than run the two steps together.
func TestAContinuationRefusesAFreshExclusiveKey(t *testing.T) {
	t.Parallel()
	h := continuedUnderAnotherBuild(t, nil, nil)
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 3 })
	for index, block := range h.capability.definitions {
		if block.ID != "alpha" {
			h.capability.definitions[index].Exclusive = []string{"path:/k"}
		}
	}
	var lock sync.Mutex
	inFlight := map[string]bool{}
	h.capability.hold = func(block string) {
		lock.Lock()
		inFlight[block] = true
		if len(inFlight) > 1 {
			t.Errorf("in flight together: %v", slices.Sorted(maps.Keys(inFlight)))
		}
		lock.Unlock()
		time.Sleep(20 * time.Millisecond)
		lock.Lock()
		delete(inFlight, block)
		lock.Unlock()
	}
	requireEdgesMoved(t, h, "gives the step beta the exclusive key path:/k")
}

// D-A3b-B1: a destroy continuation whose fresh removal differs from its frozen
// one only in an exclusive key or a throttle refuses
// engine.edges-moved with only the registering-build exit; a fresh dependency
// alone is merged.
func TestADestroyContinuationRefusesAnEdgeOtherThanADependency(t *testing.T) {
	t.Parallel()
	operation := operationstore.Operation{ID: "op", Verb: reconciliation.Destroy, State: reconciliation.OperationFailed}
	states := reconciliation.BlockStates{"alpha": reconciliation.BlockDone}
	frozen := changePlan(t, definition("alpha"), definition("beta"), definition("gamma"))
	for name, edit := range map[string]func(*reconciliation.BlockDefinition){
		"an exclusive key": func(block *reconciliation.BlockDefinition) { block.Exclusive = []string{"path:/k"} },
		"a throttle":       func(block *reconciliation.BlockDefinition) { block.Throttle = "ceph-orchestrator/t" },
	} {
		t.Run(name, func(t *testing.T) {
			beta := definition("beta")
			edit(&beta)
			proof := Service{}.mergedContinuation(nil, operation, frozen, changePlan(t, definition("alpha"), beta, definition("gamma")), states)
			reported := diagnostics.Of(proof.refusal)
			if proof.proved || len(reported) != 1 || reported[0].Code != engineEdgesMoved.Code || !reflect.DeepEqual(reported[0].Exits, []diagnostics.Exit{{Kind: diagnostics.ExitRegisteringBuild}}) {
				t.Fatalf("the destroy continuation proved %v with %+v", proof.proved, reported)
			}
		})
	}
	proof := Service{}.mergedContinuation(nil, operation, frozen, changePlan(t, definition("alpha"), waiting("beta", "gamma"), definition("gamma")), states)
	if !proof.proved || proof.edges == nil {
		t.Fatalf("a fresh dependency alone was not merged: %+v", proof)
	}
	if beta, _ := proof.edges.Block("beta"); !slices.Equal(beta.Dependencies, []string{"gamma"}) || len(beta.Exclusive) != 0 {
		t.Fatalf("the overlay gives beta %+v", beta.BlockDefinition)
	}
}
