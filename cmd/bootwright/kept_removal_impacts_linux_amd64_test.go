//go:build linux && amd64

package main

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Every kept-host removal a corpus plan can take back, the Ceph cluster on
// HA reference's physical hosts and its dependents included, freezes into a
// valid removal plan: each impact stays within the plan's description bound.
func TestEveryKeptHostRemovalFreezesIntoAValidPlan(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	checked := 0
	for _, input := range plannedCorpus(t) {
		for _, block := range input.plan.Plan.Blocks {
			capability, found := resolver.Resolve(block.Kind, block.Implementation)
			kept, keeps := capability.(lifecycle.KeptHostRemoval)
			if !found || !keeps {
				continue
			}
			removal, err := kept.KeptHostsRemoval(context.Background(), block)
			if err != nil {
				continue
			}
			definition := block.BlockDefinition
			definition.Dependencies, definition.Prerequisites, definition.Exclusive, definition.Hosts = nil, nil, nil, nil
			// This synthetic plan checks description bounds. The engine
			// derives removal authorizations from its separately frozen effects.
			definition.Consumes = nil
			definition.Description, definition.Impacts = removal.Description, removal.Impacts
			if _, err := reconciliation.NewPlan(reconciliation.Destroy, []reconciliation.BlockDefinition{definition}); err != nil {
				t.Errorf("%s: the kept-host removal of %s does not freeze: %v %v", input.name, block.ID, diagnostics.Of(err), removal.Impacts)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("no corpus plan holds a kept-host removal")
	}
}
