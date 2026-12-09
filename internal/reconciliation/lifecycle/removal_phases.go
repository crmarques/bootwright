package lifecycle

import (
	"cmp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

// removalPhases follows frozen dependencies and capability opt-in, never kind alone.
type removalPhases struct {
	effects          map[string]bool
	machines         map[string]bool
	retired          map[string]bool
	retirementProofs map[string][][]string
	leavesWith       map[string][]string
	preStop          map[string]bool
	preStopMachines  map[string]bool
	survivors        map[string][]SurvivingConsumer
	outlived         []consumerEdge
	covers, needs    map[string]string
	survives         map[string][]reconciliation.Survivor
	power            map[string][]reconciliation.HostNeed
	influence        map[string][]string
	gone             map[string]string
	order            map[string]frozenStep
	gates            []reconciliation.BlockDefinition
	refused          error
	modes            map[string]keptMode
	modesRefused     error
}

func (s Service) computePhases(plan reconciliation.Plan) removalPhases {
	if plan.Verb != reconciliation.Destroy {
		return removalPhases{effects: map[string]bool{}, machines: map[string]bool{}, retired: map[string]bool{}, preStop: map[string]bool{}, preStopMachines: map[string]bool{}, survivors: map[string][]SurvivingConsumer{}}
	}
	plan = removalGraph(plan)
	proofs := map[string][][]string{}
	retired, consumerHosts, survivors, witnesses, outlived := s.retiredWithHosts(plan, proofs)
	roles, waived := s.survivorRoles(plan), waivedRoots(plan)
	for {
		boundary := s.deferral(plan, retired)
		boundary.retired, boundary.survivors, boundary.retirementProofs, boundary.outlived = retired, survivors, proofs, outlived
		boundary.leavesWith = map[string][]string{}
		unretired := false
		for _, block := range plan.Blocks {
			if retired[block.ID] && (s.hostsDeferred(withWaivedRoots(block, waived), roles, plan, boundary.machines) || machinesDeferred(consumerHosts[block.ID], plan, boundary.machines)) {
				delete(retired, block.ID)
				unretired = true
			}
		}
		if !unretired {
			for id, retires := range retired {
				if retires {
					boundary.leavesWith[id] = witnesses[id]
				}
			}
			s.preStopRemoval(plan, &boundary)
			boundary.covers, boundary.needs = s.coverageFacts(plan)
			boundary.survives = s.survivorFacts(plan, boundary.leavesWith)
			boundary.power, boundary.influence, boundary.gone = s.removalColumn(plan, retired, consumerHosts)
			boundary.order, boundary.gates, boundary.refused = s.removalOrder(plan, boundary)
			boundary.modes, boundary.modesRefused = s.keptModes(plan, boundary)
			return boundary
		}
	}
}

func (s Service) preStopRemoval(plan reconciliation.Plan, boundary *removalPhases) {
	boundary.preStop, boundary.preStopMachines = map[string]bool{}, map[string]bool{}
	for _, block := range plan.Blocks {
		if facts, _ := s.factsOf(block); facts.PreStopRemoval {
			boundary.preStop[block.ID] = true
		}
	}
	after := map[string]bool{}
	for _, block := range plan.Blocks {
		after[block.ID] = boundary.preStop[block.ID]
		for _, dependency := range block.Dependencies {
			after[block.ID] = after[block.ID] || after[dependency]
		}
		if block.HomeStage() != reconciliation.StageMachines || !after[block.ID] || boundary.preStop[block.ID] || boundary.machines[block.ID] {
			continue
		}
		capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		if contractOf(capability).ProbesQuiescence {
			boundary.preStopMachines[block.ID] = true
		}
	}
}

func (s Service) hostsDeferred(block reconciliation.Block, roles hostFates, plan reconciliation.Plan, deferred map[string]bool) bool {
	survives := s.survivingHosts(block, roles)
	hosts := slices.DeleteFunc(s.witnessHosts(block), func(machine string) bool { return survives[machine] })
	return machinesDeferred(hosts, plan, deferred)
}

func (s Service) hostsOf(block reconciliation.Block) []string {
	answering, answers := s.capabilityOf(block).(Hosts)
	if !answers || s.recordsNothing(block) {
		return nil
	}
	uses, err := answering.Hosts(block)
	if err != nil {
		return nil
	}
	return capability.Machines(uses)
}

func (s Service) hostRoles(plan reconciliation.Plan) (map[string]bool, map[string]bool) {
	installed, provided := map[string]bool{}, map[string]bool{}
	for _, block := range plan.Blocks {
		switch link, own := s.ownHost(block); {
		case own && link.Relation == Realizes:
			installed[link.Machine] = true
		case own && link.Relation == Claims:
			provided[link.Machine] = true
		}
	}
	for machine := range installed {
		delete(provided, machine)
	}
	return installed, provided
}

func (s Service) survivingHosts(block reconciliation.Block, roles hostFates) map[string]bool {
	facts, _ := s.factsOf(block)
	leaving, binds := facts.Machines(RunsOn), facts.Bound
	survives := map[string]bool{}
	for _, machine := range s.hostsOf(block) {
		survives[machine] = !roles.leaves[machine] && !roles.installed[machine] && (roles.claimed[machine] || binds && !slices.Contains(leaving, machine))
	}
	return survives
}

type hostFates struct{ installed, claimed, leaves map[string]bool }

func (s Service) survivorRoles(plan reconciliation.Plan) hostFates {
	installed, claimed := s.hostRoles(plan)
	return hostFates{installed: installed, claimed: claimed, leaves: s.leavingHosts(plan)}
}

func (s Service) leavingHosts(plan reconciliation.Plan) map[string]bool {
	leaves := map[string]bool{}
	for _, block := range plan.Blocks {
		link, own := s.ownHost(block)
		if !own {
			continue
		}
		capability := s.capabilityOf(block)
		deletion, deletes := capability.(MachineDeletion)
		release, releases := capability.(MachineRelease)
		if deletes && deletion.DeletesMachine(block) || releases && release.ReleasesMachine(block) && link.Relation == Realizes {
			leaves[link.Machine] = true
		}
	}
	return leaves
}

func (s Service) survivorFacts(plan reconciliation.Plan, leavesWith map[string][]string) map[string][]reconciliation.Survivor {
	roles := s.survivorRoles(plan)
	before, cleans := reachBefore(plan), map[string][]string{}
	for _, block := range plan.Blocks {
		if cleaner, declares := s.capabilityOf(block).(SurvivorCleanup); declares {
			cleans[block.ID], _ = cleaner.CleansSurvivors(block)
		}
	}
	survives, waived := map[string][]reconciliation.Survivor{}, waivedRoots(plan)
	for _, block := range plan.Blocks {
		provided := s.survivingHosts(withWaivedRoots(block, waived), roles)
		for _, machine := range s.hostsOf(block) {
			if !provided[machine] {
				continue
			}
			survivor := reconciliation.Survivor{Machine: machine, RemovedBy: block.ID}
			if len(leavesWith[block.ID]) != 0 && !slices.Contains(cleans[block.ID], machine) {
				survivor.RemovedBy = laterCleaner(plan, block.ID, machine, before, cleans)
			}
			survives[block.ID] = append(survives[block.ID], survivor)
		}
		slices.SortFunc(survives[block.ID], func(a, b reconciliation.Survivor) int { return strings.Compare(a.Machine, b.Machine) })
	}
	return survives
}

func machinesDeferred(hosts []string, plan reconciliation.Plan, deferred map[string]bool) bool {
	return slices.ContainsFunc(plan.Blocks, func(candidate reconciliation.Block) bool {
		return deferred[candidate.ID] && slices.Contains(hosts, candidate.Object)
	})
}

func (s Service) deferral(plan reconciliation.Plan, retired map[string]bool) removalPhases {
	boundary := removalPhases{effects: map[string]bool{}, machines: map[string]bool{}}
	for _, block := range plan.Blocks {
		if len(s.onlineNeed(plan, block, retired[block.ID])) != 0 {
			boundary.effects[block.ID] = true
		}
	}
	// Dependency order makes one propagation pass cover all transitive dependents.
	after := map[string]bool{}
	for _, block := range plan.Blocks {
		after[block.ID] = boundary.effects[block.ID]
		for _, dependency := range block.Dependencies {
			after[block.ID] = after[block.ID] || after[dependency]
		}
		if block.HomeStage() == reconciliation.StageMachines && after[block.ID] && !boundary.effects[block.ID] {
			capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
			if contractOf(capability).ProbesQuiescence {
				boundary.machines[block.ID] = true
			}
		}
	}
	return boundary
}

func reachBefore(plan reconciliation.Plan) map[string]map[string]bool {
	before := map[string]map[string]bool{}
	for _, block := range plan.Blocks {
		reach := map[string]bool{}
		for _, dependency := range block.Dependencies {
			reach[dependency] = true
			for id := range before[dependency] {
				reach[id] = true
			}
		}
		before[block.ID] = reach
	}
	return before
}

func (s Service) retiredWithHosts(plan reconciliation.Plan, proofs map[string][][]string) (map[string]bool, map[string][]string, map[string][]SurvivingConsumer, map[string][]string, []consumerEdge) {
	before, steps := reachBefore(plan), s.candidateSteps(plan)
	meets := func(block, after reconciliation.Block, need, machine string) bool {
		return before[block.ID][after.ID] && s.meetsNeed(steps[block.ID], block, after, need, machine)
	}
	retired, witnessed := map[string]bool{}, map[string][]string{}
	roles := s.survivorRoles(plan)
	waived := waivedRoots(plan)
	for _, block := range plan.Blocks {
		seen := withWaivedRoots(block, waived)
		need, bound := s.boundNeed(seen)
		if !bound {
			continue
		}
		perHost := hostWitnesses(plan, block, s.witnessHosts(seen), s.survivingHosts(seen, roles), proofs != nil, func(candidate reconciliation.Block, machine string) bool {
			return meets(candidate, block, need, machine)
		})
		retired[block.ID] = len(perHost) != 0
		if !retired[block.ID] {
			continue
		}
		var first []string
		for _, witnesses := range perHost {
			first = append(first, witnesses[0])
		}
		slices.Sort(first)
		witnessed[block.ID] = slices.Compact(first)
		if proofs != nil {
			proofs[block.ID] = perHost
		}
	}
	consumerHosts, direct, outlived := s.consumers(plan, retired, before, roles)
	survivors := map[string][]SurvivingConsumer{}
	for _, block := range plan.Blocks {
		if _, bound := retired[block.ID]; !bound {
			continue
		}
		found := slices.Clone(direct[block.ID])
		for _, earlier := range plan.Blocks {
			if before[block.ID][earlier.ID] {
				found = append(found, direct[earlier.ID]...)
			}
		}
		if len(found) == 0 {
			continue
		}
		slices.SortFunc(found, compareSurvivors)
		survivors[block.ID] = slices.Compact(found)
		retired[block.ID] = false
	}
	return retired, consumerHosts, s.withServiceEdges(plan, survivors, &outlived), witnessed, outlived
}

func (s Service) withServiceEdges(plan reconciliation.Plan, survivors map[string][]SurvivingConsumer, outlived *[]consumerEdge) map[string][]SurvivingConsumer {
	for _, edge := range s.serviceEdges(plan) {
		if edge.class == providedEdge {
			*outlived = append(*outlived, edge)
			continue
		}
		found := append(survivors[edge.provider.ID], edge.survivor())
		slices.SortFunc(found, compareSurvivors)
		survivors[edge.provider.ID] = slices.Compact(found)
	}
	return survivors
}

type candidateStep struct {
	resolved, nothing bool
	link              HostLink
	own               bool
	coverage          string
	terminal          HostRetirement
}

func (s Service) candidateSteps(plan reconciliation.Plan) map[string]candidateStep {
	steps := make(map[string]candidateStep, len(plan.Blocks))
	for _, block := range plan.Blocks {
		capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
		terminal, _ := capability.(HostRetirement)
		link, own := s.ownHost(block)
		steps[block.ID] = candidateStep{resolved: ok, nothing: s.recordsNothing(block), link: link, own: own, coverage: s.coverage(block), terminal: terminal}
	}
	return steps
}

func (s Service) meetsNeed(step candidateStep, block, after reconciliation.Block, need, machine string) bool {
	if step.nothing || !step.resolved {
		return false
	}
	if step.retiresHost(block, after, need, machine) {
		return true
	}
	coverage := step.coverage
	if !step.own || step.link.Machine != machine || coverage == "" {
		return false
	}
	return need == reconciliation.NeedHostReleased || need == reconciliation.NeedRootGone && (reconciliation.RootGone(coverage) || coverage == reconciliation.CoverageWaived && s.cleansKeptRoot(after))
}

func (step candidateStep) retiresHost(block, after reconciliation.Block, need, machine string) bool {
	return step.terminal != nil && need == reconciliation.NeedHostReleased && step.terminal.RetiresHost(block, after, machine)
}

func (s Service) coverage(block reconciliation.Block) string {
	capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
	covering, covers := capability.(HostCoverage)
	if _, own := s.ownHost(block); !ok || !covers || !own || s.recordsNothing(block) {
		return ""
	}
	if coverage := covering.Coverage(block); reconciliation.KnownCoverage(coverage) {
		return coverage
	}
	return ""
}

func (s Service) coverageFacts(plan reconciliation.Plan) (map[string]string, map[string]string) {
	covers, needs, waived := map[string]string{}, map[string]string{}, waivedRoots(plan)
	for _, block := range plan.Blocks {
		if coverage := s.coverage(block); coverage != "" {
			covers[block.ID] = coverage
		}
		capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
		facts, err := s.factsOf(withWaivedRoots(block, waived))
		if !ok || !facts.Bound || s.recordsNothing(block) || len(s.hostsOf(block)) == 0 || err != nil || len(facts.Machines(RunsOn)) == 0 {
			continue
		}
		if need := retirementNeed(capability, withWaivedRoots(block, waived)); reconciliation.KnownNeed(need) {
			needs[block.ID] = need
		}
	}
	return covers, needs
}

func (s Service) cleansKeptRoot(block reconciliation.Block) bool {
	capability := s.capabilityOf(block)
	_, cleans := capability.(RetainedRootRelease)
	return cleans && contractOf(capability).RetirementNeed == reconciliation.NeedHostReleased
}

func retirementNeed(capability Capability, block reconciliation.Block) string {
	need := contractOf(capability).RetirementNeed
	if need == "" {
		return ""
	}
	if retained, scoped := capability.(RetainedRootRelease); scoped && need == reconciliation.NeedHostReleased {
		if releases, err := retained.ReleasesRetainedRoots(block); err != nil || !releases {
			return reconciliation.NeedRootGone
		}
	}
	return need
}

func (s Service) consumers(plan reconciliation.Plan, bound map[string]bool, before map[string]map[string]bool, roles hostFates) (map[string][]string, map[string][]SurvivingConsumer, []consumerEdge) {
	removed := func(machine string) bool { return roles.leaves[machine] }
	hosts, survivors := map[string][]string{}, map[string][]SurvivingConsumer{}
	var outlived []consumerEdge
	for _, consumer := range plan.Blocks {
		capability, ok := s.capabilities.Resolve(consumer.Kind, consumer.Implementation)
		reader, reads := capability.(ProducedInputConsumer)
		if !ok || !reads {
			continue
		}
		own := reconciliation.ObjectRef{Kind: consumer.Kind, Object: consumer.Object}
		inputs, err := reader.ProducedInputs(consumer)
		if err != nil {
			for _, provider := range plan.Blocks {
				if _, isBound := bound[provider.ID]; isBound && before[provider.ID][consumer.ID] {
					survivors[provider.ID] = append(survivors[provider.ID], SurvivingConsumer{Consumer: own, Provider: reconciliation.ObjectRef{Kind: provider.Kind, Object: provider.Object}})
				}
			}
			continue
		}
		home, machines := s.home(plan, consumer, capability)
		leaves := len(machines) != 0 && !slices.ContainsFunc(machines, func(machine string) bool { return !removed(machine) })
		kept := slices.DeleteFunc(slices.Clone(machines), removed)
		provided := len(kept) != 0 && !slices.ContainsFunc(kept, func(machine string) bool { return roles.installed[machine] || !roles.claimed[machine] })
		for _, input := range inputs {
			for _, provider := range plan.Blocks {
				if _, isBound := bound[provider.ID]; !isBound || provider.Kind != input.Kind || provider.Object != input.Object {
					continue
				}
				if !leaves && provided {
					outlived = append(outlived, consumerEdge{consumer: consumer, provider: provider, kept: kept, class: providedEdge})
					continue
				}
				if !leaves {
					survivors[provider.ID] = append(survivors[provider.ID], SurvivingConsumer{Consumer: home, Provider: reconciliation.ObjectRef{Kind: provider.Kind, Object: provider.Object}})
					continue
				}
				hosts[provider.ID] = append(hosts[provider.ID], machines...)
			}
		}
	}
	for id := range hosts {
		slices.Sort(hosts[id])
		hosts[id] = slices.Compact(hosts[id])
	}
	return hosts, survivors, outlived
}

func (s Service) home(plan reconciliation.Plan, consumer reconciliation.Block, capability Capability) (reconciliation.ObjectRef, []string) {
	own := reconciliation.ObjectRef{Kind: consumer.Kind, Object: consumer.Object}
	hosted, ok := capability.(HostedConsumer)
	if !ok {
		return own, nil
	}
	home, err := hosted.HostObject(consumer)
	if err != nil || home.Kind == "" || home.Object == "" {
		return own, nil
	}
	machines := []string{}
	for _, block := range plan.Blocks {
		if block.Kind != home.Kind || block.Object != home.Object {
			continue
		}
		facts, err := s.factsOf(block)
		if err != nil {
			return home, nil
		}
		found := facts.Machines(NodeOf)
		if len(found) == 0 && (facts.Bound || len(facts.Hosts) != 0) {
			return home, nil
		}
		machines = append(machines, found...)
	}
	slices.Sort(machines)
	return home, slices.Compact(machines)
}

const outlivingConsumerRemedy = "run the consumer on owned virtual node Machines this context deletes or bare-metal Machines it releases, or keep this context while the consumer runs"

const survivingConsumerRemedy = "keep this context while the consumer runs; a destroy takes back what a consumer uses only when the consumer leaves with owned virtual node Machines the same destroy deletes, or bare-metal Machines it releases after proving them powered off"

func survivorRefusal(blocks []reconciliation.Block, survivors map[string][]SurvivingConsumer) error {
	var consumers []string
	retired := map[string][]string{}
	for _, block := range blocks {
		found := survivors[block.ID]
		if len(found) == 0 {
			continue
		}
		named, object := consumption(found), block.Kind+"/"+block.Object
		if !slices.Contains(consumers, named) {
			consumers = append(consumers, named)
		}
		if !slices.Contains(retired[named], object) {
			retired[named] = append(retired[named], object)
		}
	}
	if len(consumers) == 0 {
		return nil
	}
	for index, named := range consumers {
		consumers[index] = named + " and survives this destroy, which takes back " + strings.Join(retired[named], ", ")
	}
	return destroyConsumerSurvives.Fail("this removal would take back state that is still in use: "+strings.Join(consumers, "; "), "")
}

func consumption(survivors []SurvivingConsumer) string {
	named := make([]string, 0, len(survivors))
	for _, survivor := range survivors {
		named = append(named, survivor.Consumer.Kind+"/"+survivor.Consumer.Object+" consumes "+survivor.Provider.Kind+"/"+survivor.Provider.Object)
	}
	return strings.Join(named, ", ")
}

func (s Service) removalWarnings(plan reconciliation.Plan) []diagnostics.Diagnostic {
	if plan.Verb != reconciliation.Apply {
		return nil
	}
	inverse, err := plan.Inverse()
	if err != nil {
		return nil
	}
	_, _, survivors, _, outlived := s.retiredWithHosts(inverse, nil)
	var found []SurvivingConsumer
	for _, block := range inverse.Blocks {
		found = append(found, survivors[block.ID]...)
	}
	slices.SortFunc(found, compareSurvivors)
	var warnings []diagnostics.Diagnostic
	for _, survivor := range slices.Compact(found) {
		warnings = append(warnings, warned(planConsumerOutlivesDestroy,
			"a destroy of this context refuses before registration while "+consumption([]SurvivingConsumer{survivor})+" and outlives that destroy",
			outlivingConsumerRemedy))
	}
	for _, edge := range outlived {
		warnings = append(warnings, edge.providedWarning())
	}
	return warnings
}

func (s Service) refuseUnremovable(plan reconciliation.Plan) error {
	refused, err := s.unremovable(plan, "error")
	if err != nil || len(refused) == 0 {
		return err
	}
	return &diagnostics.Failure{Diagnostics: refused}
}

func (s Service) unremovableWarnings(plan reconciliation.Plan) []diagnostics.Diagnostic {
	if plan.Verb != reconciliation.Apply {
		return nil
	}
	warnings, _ := s.unremovable(plan, "warning")
	return warnings
}

func (s Service) unremovable(plan reconciliation.Plan, severity string) ([]diagnostics.Diagnostic, error) {
	var rows []diagnostics.Diagnostic
	for _, block := range plan.Blocks {
		capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
		source, checks := capability.(RemovalPrerequisites)
		if !ok || !checks {
			continue
		}
		unmet, err := source.RemovalPrerequisites(block)
		if err != nil {
			return nil, planCapabilityDefect.Fail("the request of block "+block.ID+" cannot be read, so its removal cannot be checked", "")
		}
		for _, row := range unmet {
			rows = append(rows, diagnostics.Diagnostic{Severity: severity, Code: planRemovalUnavailable.Code, Message: row.Kind + "/" + row.Object + " " + row.Reason,
				Object: &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: row.Kind, Name: row.Object}, Field: row.Field, Remediation: row.Remedy,
				Cause: planRemovalUnavailable.Cause, Recovery: planRemovalUnavailable.Recovery, Certainty: planRemovalUnavailable.Certainty})
		}
	}
	return rows, nil
}

func compareSurvivors(a, b SurvivingConsumer) int {
	return cmp.Or(strings.Compare(a.Consumer.Kind, b.Consumer.Kind), strings.Compare(a.Consumer.Object, b.Consumer.Object), strings.Compare(a.Provider.Kind, b.Provider.Kind), strings.Compare(a.Provider.Object, b.Provider.Object))
}

func powerOffAfterOnline(plan reconciliation.Plan, phases removalPhases, states reconciliation.BlockStates) []string {
	var names []string
	for _, block := range plan.Blocks {
		rows := phases.power[block.ID]
		if block.Inverse != nil && len(block.Inverse.Hosts) != 0 {
			rows = block.Inverse.Hosts
		}
		if states.Of(block.ID) == reconciliation.BlockDone {
			continue
		}
		for _, row := range rows {
			if row.Power == reconciliation.PowerOn && !slices.Contains(names, row.Machine) {
				names = append(names, row.Machine)
			}
		}
	}
	return names
}

func pendingRetirements(plan reconciliation.Plan, phases removalPhases, states reconciliation.BlockStates) []string {
	var pending []string
	for _, block := range plan.Blocks {
		if !phases.retired[block.ID] || states.Of(block.ID) != reconciliation.BlockDone {
			continue
		}
		if slices.ContainsFunc(phases.retirementProofs[block.ID], func(witnesses []string) bool {
			return !slices.ContainsFunc(witnesses, func(id string) bool {
				return states.Of(id) == reconciliation.BlockDone
			})
		}) {
			pending = append(pending, block.ID)
		}
	}
	return pending
}

func (s Service) boundNeed(block reconciliation.Block) (string, bool) {
	capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation)
	facts, err := s.factsOf(block)
	if !ok || !facts.Bound || s.recordsNothing(block) || err != nil || len(facts.Machines(RunsOn)) == 0 {
		return "", false
	}
	need := retirementNeed(capability, block)
	return need, len(s.hostsOf(block)) != 0 && reconciliation.KnownNeed(need)
}

func (s Service) witnessHosts(block reconciliation.Block) []string {
	machines := s.hostsOf(block)
	facts, _ := s.factsOf(block)
	for _, machine := range facts.Machines(RunsOn) {
		if !slices.Contains(machines, machine) {
			machines = append(machines, machine)
		}
	}
	return machines
}

func hostWitnesses(plan reconciliation.Plan, block reconciliation.Block, machines []string, survives map[string]bool, all bool, meets func(reconciliation.Block, string) bool) [][]string {
	var perHost [][]string
	for _, machine := range machines {
		if survives[machine] {
			continue
		}
		var witnesses []string
		for _, candidate := range plan.Blocks {
			if meets(candidate, machine) {
				witnesses = append(witnesses, candidate.ID)
				if !all {
					break
				}
			}
		}
		if len(witnesses) == 0 {
			return nil
		}
		perHost = append(perHost, witnesses)
	}
	return perHost
}

func laterCleaner(plan reconciliation.Plan, id, machine string, before map[string]map[string]bool, cleans map[string][]string) string {
	for _, later := range plan.Blocks {
		if before[later.ID][id] && slices.Contains(cleans[later.ID], machine) {
			return later.ID
		}
	}
	return ""
}
