//go:build linux && amd64

package main

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

// The physical Ceph retirement step needs its hosts on and a host's disk
// discovery needs it off, so in the full plan of each Ceph discovery input
// every retirement step depends on the discovery of each host it names.
func TestAPhysicalCephRetirementRunsAfterTheDiscoveryOfEachHost(t *testing.T) {
	t.Parallel()
	inputs := map[string]func(*testing.T) reconciliation.Plan{
		"env-ha-shape+discovery": func(t *testing.T) reconciliation.Plan {
			return fullDiscoveryPlan(t, "env-ha-shape+discovery", envHaShapeDiscovery(t))
		},
		"physical-3-nodes-ceph+discovery": func(t *testing.T) reconciliation.Plan {
			return fullDiscoveryPlan(t, "physical-3-nodes-ceph+discovery", preparationInputs(t)["physical-3-nodes-ceph+discovery"])
		},
	}
	for name, plan := range inputs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			full := plan(t)
			checked := 0
			for _, block := range full.Blocks {
				if block.Implementation != ceph.PhysicalRetirementImplementation {
					continue
				}
				request, err := ceph.DecodePhysicalRetirementRequest(block.Request)
				if err != nil {
					t.Fatal(err)
				}
				for _, host := range request.Hosts {
					checked++
					if discovery := diskdiscovery.DiscoveryBlockID(host.Machine); !slices.Contains(block.Dependencies, discovery) {
						t.Errorf("%s does not run after %s: %v", block.ID, discovery, block.Dependencies)
					}
				}
			}
			if checked == 0 {
				t.Fatal("the full plan holds no physical Ceph retirement host")
			}
		})
	}
}

// fullDiscoveryPlan plans a discovery input in full, with the inventory of
// each discovery its automatic preparation plans recorded.
func fullDiscoveryPlan(t *testing.T, name string, state *compilation.State) reconciliation.Plan {
	t.Helper()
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
	return full.Plan
}
