package lifecycle

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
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
		if reconciliation.IsStopGate(block.BlockDefinition) {
			continue
		}
		if block.Inverse != nil && block.Inverse.Inverted != nil {
			inverse := *block.Inverse
			block.Dependencies, inverse.Inverted = slices.Clone(*inverse.Inverted), nil
			block.Inverse = &inverse
		}
		block.Dependencies = slices.DeleteFunc(slices.Clone(block.Dependencies), func(id string) bool { return strings.HasPrefix(id, reconciliation.StopGatePrefix) && isGate(plan, id) })
		graph.Blocks = append(graph.Blocks, block)
	}
	waves := reconciliation.ScheduleOf(graph, nil).Waves
	slices.SortStableFunc(graph.Blocks, func(a, b reconciliation.Block) int {
		return cmp.Or(waves[a.ID]-waves[b.ID], strings.Compare(a.ID, b.ID))
	})
	return graph
}

func isGate(plan reconciliation.Plan, id string) bool {
	block, found := plan.Block(id)
	return found && reconciliation.IsStopGate(block.BlockDefinition)
}

func stopGates(plan reconciliation.Plan) []reconciliation.Block {
	var gates []reconciliation.Block
	for _, block := range plan.Blocks {
		if reconciliation.IsStopGate(block.BlockDefinition) {
			gates = append(gates, block)
		}
	}
	return gates
}

func (s Service) removalOrder(graph reconciliation.Plan, phases removalPhases) (map[string]frozenStep, []reconciliation.BlockDefinition, error) {
	original := map[string][]string{}
	var preStop []string
	for _, block := range graph.Blocks {
		original[block.ID] = block.Dependencies
		if phases.preStop[block.ID] {
			preStop = append(preStop, block.ID)
		}
	}
	slices.Sort(preStop)
	order := map[string][]string{}
	for _, block := range graph.Blocks {
		dependencies := []string{}
		if !phases.preStop[block.ID] {
			seen, pending := map[string]bool{}, slices.Clone(original[block.ID])
			for len(pending) != 0 {
				id := pending[0]
				pending = pending[1:]
				if seen[id] {
					continue
				}
				seen[id] = true
				dependencies = append(dependencies, id)
				if phases.preStop[id] {
					pending = append(pending, original[id]...)
				}
			}
			if !slices.ContainsFunc(dependencies, func(id string) bool { return !phases.preStop[id] }) {
				dependencies = append(dependencies, preStop...)
			}
		}
		order[block.ID] = dependencies
	}
	gates, err := s.gateOrder(graph, phases, order)
	if err != nil {
		return nil, nil, err
	}
	steps := map[string]frozenStep{}
	for _, block := range graph.Blocks {
		step := frozenStep{phase: phaseOf(block.ID, phases), dependencies: slices.Compact(slices.Sorted(slices.Values(order[block.ID])))}
		if !slices.Equal(step.dependencies, original[block.ID]) {
			inverted := slices.Clone(original[block.ID])
			if inverted == nil {
				inverted = []string{}
			}
			step.inverted = &inverted
		}
		steps[block.ID] = step
	}
	return steps, gates, nil
}

func (s Service) gateOrder(graph reconciliation.Plan, phases removalPhases, order map[string][]string) ([]reconciliation.BlockDefinition, error) {
	eligible := func(block reconciliation.Block) bool {
		_, contained, _ := s.containers(nil, block)
		return block.Relaxation != Abandon && !contained
	}
	var preMembers, onlineMembers []reconciliation.Block
	gated := map[string]bool{}
	for _, block := range graph.Blocks {
		switch {
		case !eligible(block):
		case phases.preStopMachines[block.ID]:
			preMembers, gated[block.ID] = append(preMembers, block), true
		case phases.machines[block.ID]:
			onlineMembers, gated[block.ID] = append(onlineMembers, block), true
		}
	}
	var gates []reconciliation.BlockDefinition
	add := func(name string, members []reconciliation.Block, dependencies []string) string {
		definition, err := reconciliation.StopGateDefinition(name, members, dependencies)
		if err != nil {
			return ""
		}
		gates = append(gates, definition)
		order[definition.ID] = definition.Dependencies
		return definition.ID
	}
	if len(preMembers) != 0 {
		gate := add("pre-stop", preMembers, slices.Collect(maps.Keys(phases.preStop)))
		for _, block := range graph.Blocks {
			if phases.preStop[block.ID] {
				continue
			}
			order[block.ID] = slices.DeleteFunc(order[block.ID], func(id string) bool { return phases.preStop[id] })
			if len(order[block.ID]) == 0 {
				order[block.ID] = []string{gate}
			}
		}
	}
	effects := slices.Sorted(maps.Keys(phases.effects))
	if len(onlineMembers) != 0 {
		members := map[string]bool{}
		for _, member := range onlineMembers {
			members[member.ID] = true
		}
		reaches := reachingAny(order, members)
		dependencies := slices.Clone(effects)
		for _, member := range onlineMembers {
			for _, id := range order[member.ID] {
				if !reaches(id) {
					dependencies = append(dependencies, id)
				}
			}
		}
		gate := add("online", onlineMembers, slices.Compact(slices.Sorted(slices.Values(dependencies))))
		effects = []string{gate}
	}
	for _, block := range graph.Blocks {
		if phases.machines[block.ID] {
			order[block.ID] = append(order[block.ID], effects...)
		}
	}
	groups, err := s.retirementGroups(graph, phases, order, gated)
	if err != nil {
		return nil, err
	}
	for index, group := range groups {
		common := dependentsOfAll(order, group.after)
		gate := add("retirement-"+strconv.Itoa(index+1), group.members, group.after)
		for _, block := range graph.Blocks {
			if common[block.ID] && !slices.ContainsFunc(order[block.ID], func(id string) bool { return common[id] && !strings.HasPrefix(id, reconciliation.StopGatePrefix) }) {
				order[block.ID] = append(order[block.ID], gate)
			}
		}
	}
	var managed []reconciliation.Block
	for _, block := range graph.Blocks {
		if s.stopsOff(block, phases) && eligible(block) && !gated[block.ID] {
			managed = append(managed, block)
		}
	}
	if len(managed) != 0 {
		var roots []string
		for _, block := range graph.Blocks {
			if len(order[block.ID]) == 0 {
				roots = append(roots, block.ID)
			}
		}
		gate := add("managed", managed, nil)
		for _, id := range roots {
			order[id] = []string{gate}
		}
	}
	return gates, nil
}

func (s Service) stopsOff(block reconciliation.Block, phases removalPhases) bool {
	link, own := s.ownHost(block)
	return own && link.Relation == Realizes && slices.Contains(phases.power[block.ID], reconciliation.HostNeed{Machine: link.Machine, Power: reconciliation.PowerOff})
}

type retirementGroup struct {
	after   []string
	members []reconciliation.Block
}

func (s Service) retirementGroups(graph reconciliation.Plan, phases removalPhases, order map[string][]string, gated map[string]bool) ([]retirementGroup, error) {
	waitFor, waived := map[string][]string{}, waivedRoots(graph)
	for _, block := range graph.Blocks {
		if !phases.retired[block.ID] {
			continue
		}
		facts, err := s.factsOf(withWaivedRoots(block, waived))
		if err != nil {
			return nil, err
		}
		for _, host := range facts.OnlineRetirement {
			waitFor[host] = append(waitFor[host], block.ID)
		}
	}
	var groups []retirementGroup
	byKey := map[string]int{}
	for _, block := range graph.Blocks {
		after := waitFor[block.Object]
		_, contained, _ := s.containers(nil, block)
		if len(after) == 0 || gated[block.ID] || !s.stopsOff(block, phases) || block.Relaxation == Abandon || contained {
			continue
		}
		if !dependentsOfAll(order, after)[block.ID] {
			return nil, engineRecordsDamaged.Fail("Machine/"+block.Object+" does not follow its online retirement", "")
		}
		key := strings.Join(after, "\x00")
		at, found := byKey[key]
		if !found {
			at = len(groups)
			byKey[key] = at
			groups = append(groups, retirementGroup{after: after})
		}
		groups[at].members = append(groups[at].members, block)
		gated[block.ID] = true
	}
	return groups, nil
}

func reachingAny(order map[string][]string, targets map[string]bool) func(string) bool {
	memo := map[string]bool{}
	var reaches func(string) bool
	reaches = func(id string) bool {
		if known, seen := memo[id]; seen {
			return known
		}
		memo[id] = targets[id]
		for _, dependency := range order[id] {
			if memo[id] {
				break
			}
			memo[id] = reaches(dependency)
		}
		return memo[id]
	}
	return reaches
}

func dependentsOfAll(order map[string][]string, prerequisites []string) map[string]bool {
	common := map[string]bool{}
	for id := range order {
		common[id] = true
	}
	for _, prerequisite := range prerequisites {
		reaches := reachingAny(order, map[string]bool{prerequisite: true})
		for id := range common {
			if id == prerequisite || !reaches(id) {
				delete(common, id)
			}
		}
	}
	return common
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

func proveGates(plan reconciliation.Plan, computed []reconciliation.BlockDefinition, remedy string) error {
	frozen := stopGates(plan)
	names := func(ids []string) string {
		if len(ids) == 0 {
			return "no stop step"
		}
		return strings.Join(ids, ", ")
	}
	var frozenIDs, computedIDs []string
	for _, gate := range frozen {
		frozenIDs = append(frozenIDs, gate.ID)
	}
	for _, gate := range computed {
		computedIDs = append(computedIDs, gate.ID)
	}
	slices.Sort(frozenIDs)
	slices.Sort(computedIDs)
	if !slices.Equal(frozenIDs, computedIDs) {
		return destroyInverseMoved.Fail("the removal plan froze the stop steps "+names(frozenIDs)+", and this executable computes "+names(computedIDs), remedy)
	}
	for _, gate := range computed {
		block, _ := plan.Block(gate.ID)
		if string(block.Request) != string(gate.Request) {
			return destroyInverseMoved.Fail("the removal plan froze that the stop step "+gate.ID+" stops "+gateMachines(block.BlockDefinition)+", and this executable computes "+gateMachines(gate), remedy)
		}
		if !slices.Equal(block.Dependencies, gate.Dependencies) {
			return destroyInverseMoved.Fail("the removal plan froze that the stop step "+gate.ID+" runs after "+leavesWithList(block.Dependencies)+", and this executable computes "+leavesWithList(gate.Dependencies), remedy)
		}
	}
	return nil
}

func gateMachines(gate reconciliation.BlockDefinition) string {
	request, err := reconciliation.StopGateMembers(gate)
	if err != nil || len(request.Blocks) == 0 {
		return "no Machine"
	}
	return strings.Join(request.Blocks, ", ")
}
