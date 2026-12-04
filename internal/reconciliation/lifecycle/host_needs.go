package lifecycle

import (
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func (s Service) removalColumn(plan reconciliation.Plan, retired map[string]bool, consumerHosts map[string][]string) (map[string][]reconciliation.HostNeed, map[string][]string) {
	power, influence := map[string][]reconciliation.HostNeed{}, map[string][]string{}
	for _, block := range plan.Blocks {
		facts, _ := s.factsOf(block)
		var rows []reconciliation.HostNeed
		need := func(state string, machines ...string) {
			for _, machine := range machines {
				rows = append(rows, reconciliation.HostNeed{Machine: machine, Power: state})
			}
		}
		if link, own := s.ownHost(block); own {
			if link.Relation == Realizes {
				need(reconciliation.PowerOff, link.Machine)
			}
			if coverage := s.coverage(block); coverage != "" && coverage != reconciliation.CoverageWaived {
				need(reconciliation.PowerOff, link.Machine)
			}
			if facts.PreStopRemoval {
				need(reconciliation.PowerOn, link.Machine)
			}
		}
		if !retired[block.ID] && facts.OnlineRemoval {
			need(reconciliation.PowerOn, s.witnessHosts(block)...)
		}
		if !retired[block.ID] && facts.KeptOnline {
			need(reconciliation.PowerOn, facts.OnlineKept...)
		}
		need(reconciliation.PowerOn, facts.OnlineRetirement...)
		if retired[block.ID] {
			need(reconciliation.PowerOff, consumerHosts[block.ID]...)
		}
		rows = append(rows, s.keptNeeds(block, frozenKeptHosts(block))...)
		if rows = sortedNeeds(rows); len(rows) != 0 {
			power[block.ID] = rows
		}
		if changes := s.influenceOf(block, facts); len(changes) != 0 {
			influence[block.ID] = changes
		}
	}
	return power, influence
}

func (s Service) keptNeeds(block reconciliation.Block, hosts []string) []reconciliation.HostNeed {
	state := reconciliation.PowerOff
	if facts, _ := s.factsOf(block); facts.KeptOnline {
		state = reconciliation.PowerOn
	}
	rows := make([]reconciliation.HostNeed, 0, len(hosts))
	for _, machine := range hosts {
		rows = append(rows, reconciliation.HostNeed{Machine: machine, Power: state})
	}
	return rows
}

func (s Service) influenceOf(block reconciliation.Block, facts Facts) []string {
	if !facts.Bound && len(facts.Machines(NodeOf)) == 0 {
		return nil
	}
	machines := slices.Concat(s.witnessHosts(block), facts.Machines(NodeOf), facts.OnlineRetirement, facts.OnlineKept)
	slices.Sort(machines)
	return slices.Compact(machines)
}

func offNeeds(plan reconciliation.Plan) map[string]bool {
	off := map[string]bool{}
	for _, block := range plan.Blocks {
		if block.Inverse == nil {
			continue
		}
		for _, need := range block.Inverse.Hosts {
			off[need.Machine] = off[need.Machine] || need.Power == reconciliation.PowerOff
		}
	}
	return off
}

func (s Service) keptRows(plan reconciliation.Plan, hosts map[string][]string) map[string][]reconciliation.HostNeed {
	rows := map[string][]reconciliation.HostNeed{}
	for id, kept := range hosts {
		if block, found := plan.Block(id); found && len(kept) != 0 {
			rows[id] = s.keptNeeds(block, kept)
		}
	}
	return rows
}

func (s Service) keptColumn(plan reconciliation.Plan) map[string][]reconciliation.HostNeed {
	hosts := map[string][]string{}
	for _, block := range plan.Blocks {
		hosts[block.ID] = frozenKeptHosts(block)
	}
	return s.keptRows(plan, hosts)
}

func proveKeptProjection(column map[string][]reconciliation.HostNeed, operation operationstore.Operation) error {
	remedy := "continue or replace the removal " + operation.ID + " with " + registeredWith(operation.Executable)
	recorded := map[string]string{}
	for _, target := range operation.Stage.KeptPower {
		recorded[target.Machine] = target.Power
		if target.Power == operationstore.Reachable {
			recorded[target.Machine] = operationstore.PoweredOn
		}
	}
	for _, id := range slices.Sorted(maps.Keys(column)) {
		for _, need := range column[id] {
			if recorded[need.Machine] != need.Power {
				return destroyInverseMoved.Fail(
					"the staged destroy froze that its kept Machine/"+need.Machine+" stays "+keptWord(recorded[need.Machine])+", and this executable computes that the step "+id+" needs it powered "+need.Power,
					remedy)
			}
		}
	}
	return nil
}

func keptWord(power string) string {
	if power == "" {
		return "with no power need"
	}
	return "powered " + power
}

func sortedNeeds(rows []reconciliation.HostNeed) []reconciliation.HostNeed {
	slices.SortFunc(rows, reconciliation.CompareHostNeeds)
	return slices.Compact(rows)
}

func refusePowerConflict(plan reconciliation.Plan, power map[string][]reconciliation.HostNeed) error {
	before := reachBefore(plan)
	for _, on := range plan.Blocks {
		for _, row := range power[on.ID] {
			if row.Power != reconciliation.PowerOn {
				continue
			}
			for _, off := range plan.Blocks {
				if off.ID == on.ID || before[on.ID][off.ID] || before[off.ID][on.ID] ||
					!slices.Contains(power[off.ID], reconciliation.HostNeed{Machine: row.Machine, Power: reconciliation.PowerOff}) {
					continue
				}
				return planPowerConflict.Fail(
					"the removal step "+on.ID+" needs Machine/"+row.Machine+" powered on and the step "+off.ID+" needs it powered off, and the removal order puts neither before the other",
					"")
			}
		}
	}
	return nil
}

func hostNeedList(rows []reconciliation.HostNeed) string {
	if len(rows) == 0 {
		return "no power need"
	}
	described := make([]string, 0, len(rows))
	for _, row := range rows {
		described = append(described, "Machine/"+row.Machine+" powered "+row.Power)
	}
	return strings.Join(described, ", ")
}

func machineList(machines []string) string {
	if len(machines) == 0 {
		return "no Machine"
	}
	return "Machine/" + strings.Join(machines, ", Machine/")
}
