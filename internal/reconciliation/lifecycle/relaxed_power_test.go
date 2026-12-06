package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type abandoningPowerMachine struct {
	*powerMachine
	abandonable string
}

func (m *abandoningPowerMachine) Loci(block reconciliation.Block) []Locus {
	return machineLocus(block, block.Object == m.abandonable, Abandon)
}

func (m *abandoningPowerMachine) Relax(_ context.Context, block reconciliation.Block, _, _ string) (Removal, error) {
	return Removal{Description: "leave " + block.Object + " in place", Impacts: []string{"abandon-" + block.Object}, Consumes: []string{}}, nil
}

// WP6.8: a Machine every part of which the destroy abandons keeps no power
// row, so the entry set neither reads it nor names it to stop, while every
// other Machine is read and named as before.
func TestStartPowerAndQuiescenceSkipOnlyTheAbandonedMachine(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	first := &abandoningPowerMachine{powerMachine: &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a", "node-b"), state: Quiescent}, abandonable: "node-b"}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: first, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	})
	completeApply(t, h)
	command := Command{Relaxations: abandoning("node-b")}
	removal, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName, Command: command})
	if err != nil || !slices.Equal(removal.PowerOff, []string{"node-a"}) {
		t.Fatalf("the abandoning destroy preview = %+v, %v", removal, diagnostics.Of(err))
	}
	first.readings = nil
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: command}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	frozen, stopped := currentPlan(t, h), map[string]bool{}
	for _, gate := range frozen.Blocks {
		if members, err := reconciliation.StopGateMembers(gate.BlockDefinition); err == nil {
			for _, machine := range members.Machines {
				stopped[machine] = true
			}
		}
	}
	if frozen.Verb != reconciliation.Destroy || stopped["node-b"] || !stopped["node-a"] {
		t.Fatalf("the abandoning %s plan's stop steps stop %v", frozen.Verb, stopped)
	}
	var read []string
	for _, probe := range first.readings {
		read = append(read, probe.Block.Object)
	}
	if read = slices.Compact(slices.Sorted(slices.Values(read))); !slices.Equal(read, []string{"node-a"}) {
		t.Fatalf("the abandoning destroy read the power of %v", read)
	}
	plan := currentPlan(t, h)
	for _, block := range plan.Blocks {
		if block.Object == "node-b" && block.Inverse != nil && len(block.Inverse.Hosts) != 0 {
			t.Fatalf("the abandoned step %s froze power rows %+v", block.ID, block.Inverse.Hosts)
		}
	}
	if slices.Contains(first.destroys, "machine-first-v1-node-b") || !slices.Contains(first.destroys, "machine-first-v1-node-a") {
		t.Fatalf("the abandoning destroy removed %v", first.destroys)
	}
}
