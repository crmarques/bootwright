package main

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// TestEveryRemovalBlockFreezesItsKeptAndReleasedModes holds every binding to
// one closed kept declaration on each corpus block, and every block of each
// corpus whole removal and of each admitted staged floor to frozen kept and
// released modes of the closed sets.
func TestEveryRemovalBlockFreezesItsKeptAndReleasedModes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	declarable := []string{reconciliation.OnKeptUntouched, reconciliation.OnKeptRecords, reconciliation.OnKeptBlank, reconciliation.OnKeptRefuses}
	var staged atomic.Int64
	t.Run("corpus", func(t *testing.T) {
		for _, input := range plannedCorpus(t) {
			t.Run(input.name, func(t *testing.T) {
				t.Parallel()
				applied := input.plan.Plan
				for _, block := range applied.Blocks {
					capability, ok := resolver.Resolve(block.Kind, block.Implementation)
					if !ok {
						t.Errorf("%s: no binding resolves %s", input.name, block.ID)
						continue
					}
					facts, err := capability.Facts(block)
					declared := facts.OnKept
					switch {
					case err != nil:
						t.Errorf("%s: the facts of %s: %v", input.name, block.ID, err)
					case !slices.Contains(declarable, declared.Mode) || (declared.Mode == reconciliation.OnKeptRefuses) != (declared.Reason != "") || declared.Reason != "" && !reconciliation.SafeKeptReason(declared.Reason):
						t.Errorf("%s: %s (%s) declares the kept mode %+v, outside the closed set", input.name, block.ID, block.Implementation, declared)
					}
					retiresOffline := capability.Contract().RetiresOffline != "" && !facts.KeptOnline
					if _, removes := capability.(lifecycle.KeptHostRemoval); !removes && !retiresOffline && (declared.Mode == reconciliation.OnKeptRecords || declared.Mode == reconciliation.OnKeptBlank) {
						t.Errorf("%s: %s (%s) declares %s on kept hosts and states no removal while they stay", input.name, block.ID, block.Implementation, declared.Mode)
					}
				}
				removal, err := lifecycle.RemovalPreview(ctx, resolver, applied, nil)
				if err != nil {
					t.Errorf("%s: the removal refuses: %v", input.name, diagnostics.Of(err))
					return
				}
				plans := map[string]reconciliation.Plan{"whole": removal.Plan}
				_, kept, err := lifecycle.ContractFacts(ctx, resolver, applied, removal.Plan)
				if err != nil {
					t.Errorf("%s: the facts refuse: %v", input.name, diagnostics.Of(err))
				}
				for _, floor := range kept {
					if floor.Refusal != nil || len(floor.Scope) == 0 {
						continue
					}
					plan, err := lifecycle.ContractStagedRemoval(ctx, resolver, applied, floor)
					if err != nil {
						t.Errorf("%s: the admitted %s floor does not freeze: %v", input.name, floor.Floor, diagnostics.Of(err))
						continue
					}
					plans["floor "+string(floor.Floor)] = plan
					staged.Add(1)
				}
				for name, plan := range plans {
					for _, block := range plan.Blocks {
						if reconciliation.IsStopGate(block.BlockDefinition) {
							continue
						}
						inverse := block.Inverse
						if inverse == nil || !reconciliation.KnownOnKept(inverse.OnKept) || !reconciliation.KnownOnReleased(inverse.OnReleased) || (inverse.OnKept == reconciliation.OnKeptRefuses) != (inverse.KeptReason != "") {
							t.Errorf("%s: the %s removal freezes %s with no closed kept and released modes: %+v", input.name, name, block.ID, inverse)
						}
					}
				}
			})
		}
	})
	if staged.Load() == 0 {
		t.Error("no corpus input admits a staged floor, so no staged removal was checked")
	}
}
