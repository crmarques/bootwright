package lifecycle

import (
	"context"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func (s Service) removalColumn(plan reconciliation.Plan, retired map[string]bool, consumerHosts map[string][]string) (map[string][]reconciliation.HostNeed, map[string][]string, map[string]string) {
	power, influence, gone := map[string][]reconciliation.HostNeed{}, map[string][]string{}, map[string]string{}
	waived, followed, held := waivedRoots(plan), s.followedContainers(plan), frozenLoci(plan)
	for _, block := range plan.Blocks {
		facts, _ := s.factsOf(withWaivedRoots(block, waived))
		var rows []reconciliation.HostNeed
		need := func(state string, machines ...string) {
			for _, machine := range machines {
				rows = append(rows, reconciliation.HostNeed{Machine: machine, Power: state})
			}
		}
		if link, own := s.ownHost(block); own {
			if link.Relation == Realizes {
				need(reconciliation.PowerOff, link.Machine)
				gone[block.ID] = link.Machine
			}
			if coverage := s.coverage(block); coverage != "" && coverage != reconciliation.CoverageWaived {
				need(reconciliation.PowerOff, link.Machine)
				gone[block.ID] = link.Machine
			}
			if facts.PreStopRemoval && block.Relaxation != Unregistered {
				need(reconciliation.PowerOn, link.Machine)
			}
		}
		need(reconciliation.PowerOn, s.onlineNeed(plan, block, retired[block.ID])...)
		need(reconciliation.PowerOn, followed(block)...)
		if !retired[block.ID] && facts.KeptOnline && (facts.OnlineRemoval || s.touchesKeptHost(block)) {
			need(reconciliation.PowerOn, facts.OnlineKept...)
		}
		need(reconciliation.PowerOn, facts.OnlineRetirement...)
		if retired[block.ID] {
			need(reconciliation.PowerOff, consumerHosts[block.ID]...)
		}
		rows = append(rows, s.keptNeeds(block, frozenKeptHosts(block))...)
		rows = slices.DeleteFunc(rows, func(row reconciliation.HostNeed) bool { return leavesPower(block, row, held) })
		if rows = sortedNeeds(rows); len(rows) != 0 {
			power[block.ID] = rows
		}
		if changes := s.influenceOf(withWaivedRoots(block, waived), facts); len(changes) != 0 {
			influence[block.ID] = changes
		}
	}
	return power, influence, gone
}

func (s Service) onlineNeed(plan reconciliation.Plan, block reconciliation.Block, retired bool) []string {
	block = withWaivedRoots(block, waivedRoots(plan))
	if facts, _ := s.factsOf(block); retired || !facts.OnlineRemoval {
		return nil
	}
	return s.onlineHosts(plan, block)
}

func (s Service) touchesKeptHost(block reconciliation.Block) bool {
	if len(frozenKeptHosts(block)) != 0 {
		return true
	}
	retained, scoped := s.capabilityOf(block).(RetainedRootRelease)
	if !scoped {
		return false
	}
	releases, err := retained.ReleasesRetainedRoots(block)
	return err == nil && releases
}

func leavesPower(block reconciliation.Block, row reconciliation.HostNeed, held map[string][]string) bool {
	if block.Relaxation == Abandon || row.Power == reconciliation.PowerOn && slices.Contains(held[row.Machine], Abandon) {
		return true
	}
	return slices.ContainsFunc(relaxedLoci(block), func(part reconciliation.RelaxedLocus) bool {
		return part.Machine == row.Machine && (part.Method == Abandon || part.Method == PoweredOff)
	})
}

func (s Service) onlineHosts(plan reconciliation.Plan, block reconciliation.Block) []string {
	hosts := s.witnessHosts(block)
	if link, own := s.ownHost(block); own && link.Relation == Realizes {
		hosts = slices.DeleteFunc(hosts, func(machine string) bool { return machine == link.Machine })
	}
	containers, _, _ := s.containers(plan.Blocks, block)
	return append(hosts, containers...)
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

func (s Service) proveKeptProjection(ctx context.Context, store recordReader, plan reconciliation.Plan, operation operationstore.Operation) error {
	held, err := sourceLineage(ctx, store, operation.Source)
	if err != nil {
		return err
	}
	whole, err := held.plan()
	if err != nil {
		return err
	}
	want, err := s.keptPowerOf(operation.Context, whole, s.keptColumn(plan))
	if err == nil && slices.Equal(want, operation.Stage.KeptPower) {
		return nil
	}
	return destroyInverseMoved.Fail("the staged destroy froze its kept power as "+keptList(operation.Stage.KeptPower)+
		", and this executable projects its frozen kept hosts to "+keptList(want),
		"continue or replace the removal "+operation.ID+" with "+registeredWith(operation.Executable))
}

func keptList(kept []operationstore.KeptPower) string {
	if len(kept) == 0 {
		return "no kept Machine"
	}
	named := make([]string, 0, len(kept))
	for _, target := range kept {
		named = append(named, "Machine/"+target.Machine+" "+powerWord(target.Power)+" by the step "+target.Block)
	}
	return strings.Join(named, ", ")
}

func sortedNeeds(rows []reconciliation.HostNeed) []reconciliation.HostNeed {
	slices.SortFunc(rows, reconciliation.CompareHostNeeds)
	return slices.Compact(rows)
}

func refusePowerConflict(plan reconciliation.Plan, power map[string][]reconciliation.HostNeed, gone map[string]string) error {
	before := reachBefore(plan)
	for _, on := range plan.Blocks {
		for _, row := range power[on.ID] {
			if row.Power != reconciliation.PowerOn {
				continue
			}
			for _, off := range plan.Blocks {
				if off.ID == on.ID || before[off.ID][on.ID] ||
					!slices.Contains(power[off.ID], reconciliation.HostNeed{Machine: row.Machine, Power: reconciliation.PowerOff}) {
					continue
				}
				if before[on.ID][off.ID] && gone[off.ID] == row.Machine {
					return planPowerConflict.Fail(
						"the removal step "+on.ID+" needs Machine/"+row.Machine+" powered on after the step "+off.ID+" deletes or erases it", "")
				}
				if before[on.ID][off.ID] {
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

func (s Service) followedContainers(plan reconciliation.Plan) func(reconciliation.Block) []string {
	dependents, held := map[string][]string{}, map[string][]string{}
	for _, candidate := range plan.Blocks {
		for _, dependency := range candidate.Dependencies {
			dependents[dependency] = append(dependents[dependency], candidate.ID)
		}
		if containers, contained, _ := s.containers(plan.Blocks, candidate); contained {
			held[candidate.ID] = containers
		}
	}
	return func(block reconciliation.Block) []string {
		var hosts []string
		seen, pending := map[string]bool{}, []string{block.ID}
		for len(pending) != 0 {
			next := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if !seen[next] {
				seen[next], hosts, pending = true, append(hosts, held[next]...), append(pending, dependents[next]...)
			}
		}
		return hosts
	}
}
