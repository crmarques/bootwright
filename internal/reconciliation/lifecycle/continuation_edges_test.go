package lifecycle

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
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
