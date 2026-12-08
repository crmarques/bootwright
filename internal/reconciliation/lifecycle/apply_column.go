package lifecycle

import (
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

func (s Service) freezeRegistered(definitions []reconciliation.BlockDefinition, scope *reconciliation.PreparationScope, external func(reconciliation.ObjectRef) bool, roots map[string]bool, shapes []reconciliation.BlockDefinition, trace *graphTrace) (reconciliation.Plan, []reconciliation.ObjectRef, error) {
	plan, outside, err := s.freezeTracedGraph(definitions, scope, external, roots, shapes, trace)
	if err == nil {
		plan, err = s.withApplyColumn(plan, plan)
	}
	return plan, outside, err
}

func (s Service) managedIn(over reconciliation.Plan) map[string]bool {
	managed := map[string]bool{}
	for _, block := range over.Blocks {
		if link, own := s.ownHost(block); own && link.Relation == Realizes {
			managed[link.Machine] = true
		}
	}
	return managed
}

func (s Service) withMergedColumns(frozen, merged reconciliation.Plan) (reconciliation.Plan, error) {
	if merged.Verb != reconciliation.Apply {
		return merged, nil
	}
	managed := s.managedIn(merged)
	columns := map[string][]reconciliation.ApplyHost{}
	for _, block := range merged.Blocks {
		if before, found := frozen.Block(block.ID); found && before.Hosts != nil && slices.Equal(before.Dependencies, block.Dependencies) {
			columns[block.ID] = *before.Hosts
			continue
		}
		column, err := s.columnOf(merged, block, managed)
		if err != nil {
			return reconciliation.Plan{}, err
		}
		columns[block.ID] = column
	}
	result, err := merged.WithHosts(columns)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	return result, refuseApplyPowerConflict(result, columns)
}

func (s Service) withApplyColumn(plan, over reconciliation.Plan) (reconciliation.Plan, error) {
	managed := s.managedIn(over)
	columns := map[string][]reconciliation.ApplyHost{}
	for _, block := range plan.Blocks {
		if resolved, found := over.Block(block.ID); found {
			block = resolved
		}
		column, err := s.columnOf(over, block, managed)
		if err != nil {
			return reconciliation.Plan{}, err
		}
		columns[block.ID] = column
	}
	frozen, err := plan.WithHosts(columns)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	return frozen, refuseApplyPowerConflict(over, columns)
}

func refuseApplyPowerConflict(over reconciliation.Plan, columns map[string][]reconciliation.ApplyHost) error {
	needs := map[string]map[string][]string{}
	for _, block := range over.Blocks {
		column, found := columns[block.ID]
		if !found && block.Hosts != nil {
			column = *block.Hosts
		}
		for _, row := range column {
			if row.Power == reconciliation.PowerNone {
				continue
			}
			if needs[row.Machine] == nil {
				needs[row.Machine] = map[string][]string{}
			}
			needs[row.Machine][row.Power] = append(needs[row.Machine][row.Power], block.ID)
		}
	}
	before := reachBefore(over)
	for _, machine := range slices.Sorted(maps.Keys(needs)) {
		for _, on := range needs[machine][reconciliation.PowerOn] {
			for _, off := range needs[machine][reconciliation.PowerOff] {
				if on != off && !before[on][off] && !before[off][on] {
					return planPowerConflict.Fail("the apply step "+on+" needs Machine/"+machine+" powered on and the step "+off+" needs it powered off, and the apply order puts neither before the other", "")
				}
			}
		}
	}
	return nil
}

func (s Service) columnOf(over reconciliation.Plan, block reconciliation.Block, managed map[string]bool) ([]reconciliation.ApplyHost, error) {
	reach, err := s.walkHosts(over, block, func(reconciliation.Block, reconciliation.Block) bool { return true })
	if err != nil {
		return nil, err
	}
	placed, err := s.walkHosts(over, block, func(step, dependency reconciliation.Block) bool {
		owners, theirs := reconciliation.ClusterOwners(over, step), reconciliation.ClusterOwners(over, dependency)
		return len(owners) == 0 || len(theirs) == 0 || slices.ContainsFunc(owners, func(owner string) bool { return slices.Contains(theirs, owner) })
	})
	if err != nil {
		return nil, err
	}
	booted, err := s.namedMachines(over, block)
	if err != nil {
		return nil, err
	}
	entry := contractOf(s.capabilityOf(block)).EntryPower
	link, own := s.ownHost(block)
	if own {
		booted = append(booted, link.Machine)
	}
	column := make([]reconciliation.ApplyHost, 0, len(reach))
	for _, machine := range reach {
		row := reconciliation.ApplyHost{Machine: machine, Power: reconciliation.PowerNone, Placed: slices.Contains(placed, machine)}
		switch {
		case entry == capability.EntryOff && slices.Contains(booted, machine) || own && link.Relation == Realizes && link.Machine == machine:
			row.Power = reconciliation.PowerOff
		case entry == capability.EntryRunning && managed[machine]:
			row.Power = reconciliation.PowerOn
		}
		column = append(column, row)
	}
	return column, nil
}

func (s Service) walkHosts(plan reconciliation.Plan, block reconciliation.Block, lands func(step, dependency reconciliation.Block) bool) ([]string, error) {
	var machines []string
	seen, pending := map[string]bool{}, []reconciliation.Block{block}
	for len(pending) != 0 {
		step := pending[0]
		pending = pending[1:]
		if seen[step.ID] {
			continue
		}
		seen[step.ID] = true
		if host, own := s.ownHost(step); own {
			machines = append(machines, host.Machine)
		}
		named, err := s.namedMachines(plan, step)
		if err != nil {
			return nil, err
		}
		machines = append(machines, named...)
		for _, id := range step.Dependencies {
			if dependency, found := plan.Block(id); found && !s.isStep(dependency) && dependency.Stage.AtOrAbove(reconciliation.StageClusters) && lands(step, dependency) {
				pending = append(pending, dependency)
			}
		}
	}
	slices.Sort(machines)
	return slices.Compact(machines), nil
}

func (s Service) mergedColumns(chain lineage, added, merged reconciliation.Plan) (reconciliation.Plan, reconciliation.Plan, error) {
	added, err := s.withApplyColumn(added, merged)
	if err != nil {
		return reconciliation.Plan{}, reconciliation.Plan{}, err
	}
	merged, err = chain.merged(added)
	return added, merged, err
}

func frozenColumn(block reconciliation.Block) ([]reconciliation.ApplyHost, error) {
	if block.Hosts == nil {
		return nil, engineOtherBuild.Fail("the apply step "+block.ID+" carries no frozen host column, so another build registered it", "")
	}
	return *block.Hosts, nil
}

func columnMachines(block reconciliation.Block, keep func(reconciliation.ApplyHost) bool) ([]string, error) {
	column, err := frozenColumn(block)
	if err != nil {
		return nil, err
	}
	var machines []string
	for _, row := range column {
		if keep(row) {
			machines = append(machines, row.Machine)
		}
	}
	return machines, nil
}

func landsOn(block reconciliation.Block) ([]string, error) {
	return columnMachines(block, func(row reconciliation.ApplyHost) bool { return row.Placed })
}

func reachedBy(block reconciliation.Block) ([]string, error) {
	return columnMachines(block, func(reconciliation.ApplyHost) bool { return true })
}

func startedFor(block reconciliation.Block) ([]string, error) {
	return columnMachines(block, func(row reconciliation.ApplyHost) bool { return row.Power == reconciliation.PowerOn })
}
