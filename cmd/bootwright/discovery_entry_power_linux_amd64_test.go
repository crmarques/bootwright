//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Disk discovery boots its own target, so its step needs that Machine off:
// in the full plan of every discovery input, each discovery step's apply
// column holds its own target off and no row the start set reads.
func TestADiscoveryStepNeedsItsOwnTargetOffAndStartsNothing(t *testing.T) {
	t.Parallel()
	inputs := preparationInputs(t)
	inputs["env-ha-shape+discovery"] = envHaShapeDiscovery(t)
	for name, state := range inputs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			resolver, options, identity, scope := automaticPreparation(t, name, state)
			if scope == nil {
				t.Fatal("the input needs no preparation")
			}
			prepared, err := lifecycle.PlanPreparationOffline(ctx, resolver, options, identity, state, nil, *scope)
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			var discovered []reconciliation.Block
			for _, block := range prepared.Plan.Blocks {
				if block.Implementation == diskdiscovery.DiscoveryImplementation {
					discovered = append(discovered, block)
				}
			}
			records := refinementInventories(t, state.Effective(), reconciliation.Plan{Verb: reconciliation.Apply, Blocks: discovered}, identity)
			evidence := func(_ context.Context, kind, object string) ([]lifecycle.BlockEvidence, error) {
				return slices.DeleteFunc(slices.Clone(records), func(r lifecycle.BlockEvidence) bool { return r.Kind != kind || r.Object != object }), nil
			}
			full, err := lifecycle.PlanOffline(ctx, resolver, options, identity, state, evidence)
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			reaches, err := lifecycle.ContractReach(resolver, full.Plan)
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			checked := 0
			for _, block := range full.Plan.Blocks {
				if block.Implementation != diskdiscovery.DiscoveryImplementation {
					continue
				}
				checked++
				at := slices.IndexFunc(reaches, func(reach lifecycle.BlockReach) bool { return reach.Block == block.ID })
				if at < 0 || reaches[at].Entry != capability.EntryOff {
					t.Errorf("%s declares no off entry power", block.ID)
				}
				if block.Hosts == nil || !slices.Contains(*block.Hosts, reconciliation.ApplyHost{Machine: block.Object, Power: reconciliation.PowerOff, Placed: true}) {
					t.Errorf("%s does not need its own target %s off: %v", block.ID, block.Object, block.Hosts)
					continue
				}
				if slices.ContainsFunc(*block.Hosts, func(row reconciliation.ApplyHost) bool { return row.Power == reconciliation.PowerOn }) {
					t.Errorf("%s starts a Machine before it runs: %v", block.ID, *block.Hosts)
				}
			}
			if checked == 0 {
				t.Fatal("the full plan holds no discovery step")
			}
		})
	}
}
