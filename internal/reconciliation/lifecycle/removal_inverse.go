package lifecycle

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type PreviewedRemoval struct {
	Plan                                                 reconciliation.Plan
	Effects, Machines, Retired, PreStop, PreStopMachines []string
	LeavesWith                                           map[string][]string
	StopsFirst                                           []string
	SurvivorRefusal                                      error
}

func RemovalPreview(ctx context.Context, capabilities CapabilityResolver, applied reconciliation.Plan, relaxations map[string]string) (PreviewedRemoval, error) {
	return RecordedRemovalPreview(ctx, capabilities, applied, relaxations, nil, nil)
}

func RecordedRemovalPreview(ctx context.Context, capabilities CapabilityResolver, applied reconciliation.Plan, relaxations map[string]string, unregistered map[string]bool, records func(context.Context, string) (RemovalRecords, error)) (PreviewedRemoval, error) {
	planner := Service{capabilities: capabilities}
	removal, err := planner.removalOf(ctx, applied, operationstore.Executable{}, removalInputs{relaxations: relaxations, unregistered: unregistered, recorded: planner.recordedShape(records)})
	if err != nil {
		return PreviewedRemoval{}, err
	}
	phases := planner.computePhases(removal)
	preview := PreviewedRemoval{
		Plan: removal, LeavesWith: phases.leavesWith,
		StopsFirst: planner.stopsFirst(removal, phases), SurvivorRefusal: survivorRefusal(removal.Blocks, phases.survivors),
	}
	for _, block := range removal.Blocks {
		for _, phase := range []struct {
			member bool
			blocks *[]string
		}{{phases.effects[block.ID], &preview.Effects}, {phases.machines[block.ID], &preview.Machines}, {phases.retired[block.ID], &preview.Retired},
			{phases.preStop[block.ID], &preview.PreStop}, {phases.preStopMachines[block.ID], &preview.PreStopMachines}} {
			if phase.member {
				*phase.blocks = append(*phase.blocks, block.ID)
			}
		}
	}
	return preview, nil
}

func inverseOf(retains []string, nothing string, recorded *reconciliation.Recorded, leavesWith, keptHosts, blanks []string, covers, needs string, survivors []reconciliation.Survivor) *reconciliation.Inverse {
	inverse := &reconciliation.Inverse{Retains: slices.Clone(retains), Nothing: nothing, Recorded: recorded.Clone(), LeavesWith: slices.Clone(leavesWith), KeptHosts: slices.Clone(keptHosts), Blanks: slices.Clone(blanks), Covers: covers, Needs: needs, Survivors: slices.Clone(survivors)}
	if !inverse.Stated() {
		return nil
	}
	return inverse
}

func (s Service) freezeInverse(plan reconciliation.Plan, claims map[string]removalClaim) (reconciliation.Plan, error) {
	phases := s.computePhases(plan)
	if err := s.refuseUnsafeAbandonment(plan, phases); err != nil {
		return reconciliation.Plan{}, err
	}
	effects, bases, err := s.dispositionsOf(plan, phases, claims)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	definitions := make([]reconciliation.BlockDefinition, 0, len(plan.Blocks))
	var unstated, contradicted []string
	for _, block := range plan.Blocks {
		definition := block.BlockDefinition
		var retains, keptHosts, blanks []string
		var recorded *reconciliation.Recorded
		nothing := ""
		if definition.Inverse != nil {
			retains, nothing, keptHosts, blanks = definition.Inverse.Retains, definition.Inverse.Nothing, definition.Inverse.KeptHosts, definition.Inverse.Blanks
		}
		recorded = claims[block.ID].recorded
		definition.Inverse = withEffects(inverseOf(retains, nothing, recorded, phases.leavesWith[block.ID], keptHosts, blanks, phases.covers[block.ID], phases.needs[block.ID], phases.survives[block.ID]), effects[block.ID], bases[block.ID])
		if len(definition.Impacts) == 0 && withEffects(inverseOf(retains, nothing, nil, phases.leavesWith[block.ID], keptHosts, blanks, "", "", nil), effects[block.ID], "") == nil {
			unstated = append(unstated, block.ID)
		}
		if nothing != "" && len(phases.leavesWith[block.ID]) != 0 {
			contradicted = append(contradicted, block.ID)
		}
		definitions = append(definitions, definition)
	}
	if len(unstated) != 0 {
		return reconciliation.Plan{}, destroyInverseUnstated.Fail(
			"these removal steps state no effect, nothing they keep, no step they leave with and no reason they have nothing to take back: "+strings.Join(unstated, ", "),
			"")
	}
	if len(contradicted) != 0 {
		return reconciliation.Plan{}, destroyInverseUnstated.Fail(
			"these removal steps state they have nothing to take back while their effect leaves with the steps that remove their hosts: "+strings.Join(contradicted, ", "),
			"")
	}
	return reconciliation.NewPlan(reconciliation.Destroy, definitions)
}

func withEffects(inverse *reconciliation.Inverse, effects []reconciliation.LocatedEffect, basis string) *reconciliation.Inverse {
	if len(effects) == 0 && basis == "" {
		return inverse
	}
	if inverse == nil {
		inverse = &reconciliation.Inverse{}
	}
	inverse.Effects, inverse.Basis = slices.Clone(effects), basis
	return inverse
}

func proveInverse(plan reconciliation.Plan, phases removalPhases, operation operationstore.Operation) (removalPhases, error) {
	remedy := "continue or replace the removal with the build that registered it"
	if operation.ID != "" {
		remedy = "continue or replace the removal " + operation.ID + " with " + registeredWith(operation.Executable)
	}
	for _, block := range plan.Blocks {
		frozen := block.Inverse
		if frozen == nil {
			frozen = &reconciliation.Inverse{}
		}
		if computed := phases.leavesWith[block.ID]; !slices.Equal(frozen.LeavesWith, computed) {
			return phases, destroyInverseMoved.Fail(
				"the removal plan froze that the step "+block.ID+" leaves with "+leavesWithList(frozen.LeavesWith)+", and this executable computes "+leavesWithList(computed),
				remedy)
		}
		if computed := phases.covers[block.ID]; frozen.Covers != computed {
			return phases, destroyInverseMoved.Fail(
				"the removal plan froze that the step "+block.ID+" covers "+factOrNone(frozen.Covers)+" of its Machine, and this executable computes "+factOrNone(computed),
				remedy)
		}
		if computed := phases.needs[block.ID]; frozen.Needs != computed {
			return phases, destroyInverseMoved.Fail(
				"the removal plan froze that the step "+block.ID+" needs "+factOrNone(frozen.Needs)+" of its hosts, and this executable computes "+factOrNone(computed),
				remedy)
		}
		if computed := phases.survives[block.ID]; !slices.Equal(frozen.Survivors, computed) {
			return phases, destroyInverseMoved.Fail(
				"the removal plan froze that the step "+block.ID+" leaves on its surviving hosts "+survivorList(frozen.Survivors)+", and this executable computes "+survivorList(computed),
				remedy)
		}
	}
	phases.retired = frozenRetired(plan)
	return phases, nil
}

func survivorList(survivors []reconciliation.Survivor) string {
	if len(survivors) == 0 {
		return "no host"
	}
	described := make([]string, 0, len(survivors))
	for _, survivor := range survivors {
		described = append(described, SurvivorLine(survivor))
	}
	return strings.Join(described, ", ")
}

func SurvivorLine(survivor reconciliation.Survivor) string {
	if survivor.RemovedBy == "" {
		return survivor.Machine + " (left)"
	}
	return survivor.Machine + " (removed by " + survivor.RemovedBy + ")"
}

func factOrNone(fact string) string {
	if fact == "" {
		return "nothing"
	}
	return fact
}

func frozenRetired(plan reconciliation.Plan) map[string]bool {
	retired := map[string]bool{}
	for _, block := range plan.Blocks {
		if block.Inverse != nil && len(block.Inverse.LeavesWith) != 0 {
			retired[block.ID] = true
		}
	}
	return retired
}

func leavesWithList(ids []string) string {
	if len(ids) == 0 {
		return "no step"
	}
	return strings.Join(ids, ", ")
}

func (s Service) refuseUnsafeAbandonment(plan reconciliation.Plan, phases removalPhases) error {
	abandoned, gone := map[string]bool{}, map[string]bool{}
	installed, _ := s.hostRoles(plan)
	for _, block := range plan.Blocks {
		abandoned[block.Object] = abandoned[block.Object] || block.Relaxation == Abandon
		gone[block.Object] = gone[block.Object] || reconciliation.RootGone(phases.covers[block.ID])
	}
	for _, machine := range slices.Sorted(maps.Keys(abandoned)) {
		if !abandoned[machine] || !installed[machine] || gone[machine] {
			continue
		}
		var unsafe []string
		for _, block := range plan.Blocks {
			if block.Relaxation != Abandon && s.reachesAbandoned(block, machine, phases) {
				unsafe = append(unsafe, block.ID)
			}
		}
		if len(unsafe) != 0 {
			return destroyAbandonUnsafe.Fail(
				"--authorize "+relaxationToken(machine, Abandon)+" leaves Machine/"+machine+" in place, and this destroy keeps its root disk while these steps, which cannot be abandoned, still reach it to take back what they placed there: "+strings.Join(unsafe, ", "),
				"repeat the destroy without --authorize "+relaxationToken(machine, Abandon)+" once Machine/"+machine+" can boot")
		}
	}
	return nil
}

func (s Service) reachesAbandoned(block reconciliation.Block, machine string, phases removalPhases) bool {
	if len(block.Impacts) == 0 || !slices.Contains(s.witnessHosts(block), machine) {
		return false
	}
	return !phases.retired[block.ID] || phases.needs[block.ID] == reconciliation.NeedHostReleased
}
