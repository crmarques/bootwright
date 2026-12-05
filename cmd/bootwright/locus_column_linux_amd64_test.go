package main

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// WP6.8: every part a step's capability declares an operator may relax sits
// on a Machine of that step's frozen removal column (its power rows or its
// influence) or on the Machine the step realizes or prepares, and a part that guards other Machines sits on a step whose
// influence names another Machine, over every example's removal.
func TestEveryLocusIsAMachineOfItsRemovalColumn(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	declared, guarding := 0, 0
	for _, planned := range plannedCorpus(t) {
		preview, err := lifecycle.RemovalPreview(context.Background(), resolver, planned.plan.Plan, nil)
		if err != nil {
			t.Errorf("%s: the removal refuses: %v", planned.name, diagnostics.Of(err))
			continue
		}
		for _, block := range preview.Plan.Blocks {
			capability, _ := resolver.Resolve(block.Kind, block.Implementation)
			relaxer, offers := capability.(lifecycle.RemovalLoci)
			if !offers {
				continue
			}
			var column []string
			if block.Inverse != nil {
				for _, row := range block.Inverse.Hosts {
					column = append(column, row.Machine)
				}
				column = append(column, block.Inverse.Influence...)
			}
			facts, err := capability.Facts(block)
			if err != nil {
				t.Fatalf("%s: the step %s states no facts: %v", planned.name, block.ID, err)
			}
			column = append(column, slices.Concat(facts.Machines(lifecycle.Prepares), facts.Machines(lifecycle.Realizes))...)
			for _, locus := range relaxer.Loci(block) {
				declared++
				if !slices.Contains(column, locus.Machine) {
					t.Errorf("%s: the step %s (%s) declares a part on %s outside its removal column %v", planned.name, block.ID, block.Implementation, locus.Machine, column)
				}
				if !locus.GuardsOthers {
					continue
				}
				guarding++
				if !slices.ContainsFunc(block.Inverse.Influence, func(machine string) bool { return machine != locus.Machine }) {
					t.Errorf("%s: the step %s guards others from %s, and its influence %v names no other Machine", planned.name, block.ID, locus.Machine, block.Inverse.Influence)
				}
			}
		}
	}
	if declared == 0 || guarding == 0 {
		t.Fatalf("the corpus declares %d parts, %d guarding, so the conformance compares nothing", declared, guarding)
	}
}
