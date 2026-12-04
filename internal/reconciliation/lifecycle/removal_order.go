package lifecycle

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type frozenStep struct {
	phase        string
	dependencies []string
	inverted     *[]string
}

func removalGraph(plan reconciliation.Plan) reconciliation.Plan {
	graph := plan
	graph.Blocks = make([]reconciliation.Block, 0, len(plan.Blocks))
	for _, block := range plan.Blocks {
		if block.Inverse != nil && block.Inverse.Inverted != nil {
			inverse := *block.Inverse
			block.Dependencies, inverse.Inverted = slices.Clone(*inverse.Inverted), nil
			if block.Dependencies == nil {
				block.Dependencies = []string{}
			}
			block.Inverse = &inverse
		}
		graph.Blocks = append(graph.Blocks, block)
	}
	waves := reconciliation.ScheduleOf(graph, 0).Waves
	slices.SortStableFunc(graph.Blocks, func(a, b reconciliation.Block) int {
		return cmp.Or(waves[a.ID]-waves[b.ID], strings.Compare(a.ID, b.ID))
	})
	return graph
}

func removalOrder(graph reconciliation.Plan, phases removalPhases) map[string]frozenStep {
	original := map[string][]string{}
	var preStop []string
	for _, block := range graph.Blocks {
		original[block.ID] = block.Dependencies
		if phases.preStop[block.ID] {
			preStop = append(preStop, block.ID)
		}
	}
	slices.Sort(preStop)
	steps := map[string]frozenStep{}
	for _, block := range graph.Blocks {
		step := frozenStep{phase: phaseOf(block.ID, phases), dependencies: []string{}}
		if !phases.preStop[block.ID] {
			seen, pending := map[string]bool{}, slices.Clone(original[block.ID])
			for len(pending) != 0 {
				id := pending[0]
				pending = pending[1:]
				if seen[id] {
					continue
				}
				seen[id] = true
				step.dependencies = append(step.dependencies, id)
				if phases.preStop[id] {
					pending = append(pending, original[id]...)
				}
			}
			if !slices.ContainsFunc(step.dependencies, func(id string) bool { return !phases.preStop[id] }) {
				step.dependencies = append(step.dependencies, preStop...)
			}
			slices.Sort(step.dependencies)
			step.dependencies = slices.Compact(step.dependencies)
		}
		if !slices.Equal(step.dependencies, original[block.ID]) {
			inverted := slices.Clone(original[block.ID])
			if inverted == nil {
				inverted = []string{}
			}
			step.inverted = &inverted
		}
		steps[block.ID] = step
	}
	return steps
}

func phaseOf(id string, phases removalPhases) string {
	switch {
	case phases.preStop[id]:
		return reconciliation.PhasePreStop
	case phases.effects[id]:
		return reconciliation.PhaseOnline
	case phases.machines[id], phases.preStopMachines[id]:
		return reconciliation.PhaseDeferredStop
	}
	return ""
}

func withOrder(inverse *reconciliation.Inverse, step frozenStep, replaySafe bool) *reconciliation.Inverse {
	ordered := reconciliation.Inverse{}
	if inverse != nil {
		ordered = *inverse
	}
	ordered.Phase, ordered.Inverted, ordered.ReplaySafe = step.phase, step.inverted, replaySafe
	if !ordered.Stated() {
		return nil
	}
	return &ordered
}

func invertedList(inverted *[]string) string {
	if inverted == nil {
		return "its frozen dependencies"
	}
	if len(*inverted) == 0 {
		return "no step"
	}
	return strings.Join(*inverted, ", ")
}

func phaseList(phase string) string {
	if phase == "" {
		return "no phase"
	}
	return "the " + phase + " phase"
}

func (s Service) refuseBothPhases(plan reconciliation.Plan) error {
	for _, block := range plan.Blocks {
		if facts, _ := s.factsOf(block); facts.OnlineRemoval && facts.PreStopRemoval {
			return engineRequestDefect.Fail("the removal step "+block.ID+" declares both an online and a pre-stop removal, which no single removal order honours", "")
		}
	}
	return nil
}

func proveOrder(ctx context.Context, replay CapabilityResolver, block reconciliation.Block, frozen reconciliation.Inverse, computed frozenStep, executable operationstore.Executable, remedy string) error {
	if frozen.Phase != computed.phase {
		return destroyInverseMoved.Fail("the removal plan froze the step "+block.ID+" in "+phaseList(frozen.Phase)+", and this executable computes "+phaseList(computed.phase), remedy)
	}
	if !slices.Equal(block.Dependencies, computed.dependencies) {
		return destroyInverseMoved.Fail("the removal plan froze that the step "+block.ID+" runs after "+leavesWithList(block.Dependencies)+", and this executable computes "+leavesWithList(computed.dependencies), remedy)
	}
	if (frozen.Inverted == nil) != (computed.inverted == nil) || frozen.Inverted != nil && !slices.Equal(*frozen.Inverted, *computed.inverted) {
		return destroyInverseMoved.Fail("the removal plan froze that the step "+block.ID+" was ordered from "+invertedList(frozen.Inverted)+", and this executable computes "+invertedList(computed.inverted), remedy)
	}
	if replay == nil {
		return nil
	}
	replaySafe := false
	if capability, ok := replay.Resolve(block.Kind, block.Implementation); ok {
		removal, err := capability.Removal(ctx, block)
		if err != nil {
			return unreadable(block, executable, err)
		}
		replaySafe = removal.ReplaySafe
	}
	if frozen.ReplaySafe != replaySafe {
		return destroyInverseMoved.Fail("the removal plan froze that a replay of the step "+block.ID+" is "+safety(frozen.ReplaySafe)+", and this executable computes "+safety(replaySafe), remedy)
	}
	return nil
}

func safety(safe bool) string {
	if safe {
		return "safe"
	}
	return "not safe"
}
