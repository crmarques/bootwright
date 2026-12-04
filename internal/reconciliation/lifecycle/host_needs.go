package lifecycle

import (
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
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
