package lifecycle

import (
	"context"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type removalClaim struct {
	effects  []reconciliation.LocatedEffect
	noAction bool
	recorded *reconciliation.Recorded
	reads    bool
}

func claimOf(removal Removal) removalClaim {
	return removalClaim{effects: slices.Clone(removal.Effects), noAction: removal.TakesNoAction, recorded: removal.Recorded.Clone(), reads: removal.Reads}
}

func unread(claim removalClaim, basis string) bool {
	return !claim.reads && basis == ""
}

func (c removalClaim) takesNoAction() bool {
	return c.noAction || c.recorded != nil && c.recorded.Answer == reconciliation.RecordedNoAction
}

func answerOnly(recorded *reconciliation.Recorded) *reconciliation.Recorded {
	answer := recorded.Clone()
	if answer != nil {
		answer.Absent = nil
	}
	return answer
}

type effectCover struct {
	block, coverage string
}

type effectLocations struct {
	covers   map[string][]effectCover
	reasons  map[string]string
	nodes    map[string][]string
	installs map[string]bool
}

func (s Service) effectLocations(plan reconciliation.Plan, phases removalPhases) effectLocations {
	installed, provided := s.hostRoles(plan)
	locations := effectLocations{covers: map[string][]effectCover{}, reasons: map[string]string{}, nodes: map[string][]string{}, installs: installed}
	released, waived := map[string]bool{}, map[string]bool{}
	for _, block := range plan.Blocks {
		facts, _ := s.factsOf(block)
		for _, machine := range facts.Machines(NodeOf) {
			if !slices.Contains(locations.nodes[block.Object], machine) {
				locations.nodes[block.Object] = append(locations.nodes[block.Object], machine)
			}
		}
		link, own := s.ownHost(block)
		if !own {
			continue
		}
		if coverage := phases.covers[block.ID]; coverage != "" && !abandonedPart(block, link.Machine) {
			locations.covers[link.Machine] = append(locations.covers[link.Machine], effectCover{block: block.ID, coverage: coverage})
			waived[link.Machine] = waived[link.Machine] || coverage == reconciliation.CoverageWaived
		}
		if release, releases := s.capabilityOf(block).(MachineRelease); releases && release.ReleasesMachine(block) && link.Relation == Realizes {
			released[link.Machine] = true
		}
	}
	for machine, methods := range frozenLoci(plan) {
		if slices.Contains(methods, Abandon) {
			locations.reasons[machine] = reconciliation.RetainedAbandonment
		}
	}
	for _, reasons := range []struct {
		machines map[string]bool
		reason   string
	}{{waived, reconciliation.RetainedOperatorWaiver}, {released, reconciliation.RetainedReleasedMachine}, {provided, reconciliation.RetainedOperatorHost}} {
		for machine, holds := range reasons.machines {
			if holds && locations.reasons[machine] == "" {
				locations.reasons[machine] = reasons.reason
			}
		}
	}
	return locations
}

func goneBy(location reconciliation.Location, coverage string) bool {
	switch location.Part {
	case reconciliation.MachineRoot:
		return reconciliation.RootGone(coverage)
	case reconciliation.MachineDisk:
		return slices.Contains([]string{reconciliation.CoverageDeleted, reconciliation.CoverageDataDisks, reconciliation.CoverageRootErased}, coverage)
	}
	return coverage == reconciliation.CoverageDeleted
}

func (l effectLocations) machineGone(location reconciliation.Location, machine string) []string {
	var covering []string
	for _, cover := range l.covers[machine] {
		if goneBy(location, cover.coverage) {
			covering = append(covering, cover.block)
		}
	}
	return covering
}

func (l effectLocations) gone(location reconciliation.Location, nodes []string) [][]string {
	switch location.Scope {
	case reconciliation.LocationMachine:
		if steps := l.machineGone(location, location.Machine); len(steps) != 0 {
			return [][]string{steps}
		}
	case reconciliation.LocationCluster:
		var covering [][]string
		for _, machine := range l.clusterNodes(location.Name, nodes) {
			steps := l.machineGone(reconciliation.Location{Scope: reconciliation.LocationMachine, Part: reconciliation.MachineRoot}, machine)
			if len(steps) == 0 {
				return nil
			}
			covering = append(covering, steps)
		}
		return covering
	}
	return nil
}

func (l effectLocations) clusterNodes(cluster string, nodes []string) []string {
	machines := slices.Clone(l.nodes[cluster])
	for _, machine := range nodes {
		if !slices.Contains(machines, machine) {
			machines = append(machines, machine)
		}
	}
	slices.Sort(machines)
	return machines
}

func (l effectLocations) reason(location reconciliation.Location, nodes []string) string {
	switch location.Scope {
	case reconciliation.LocationMachine:
		return l.reasons[location.Machine]
	case reconciliation.LocationCluster:
		shared := ""
		for index, machine := range l.clusterNodes(location.Name, nodes) {
			reason := l.reasons[machine]
			if reason == "" || index != 0 && reason != shared {
				return ""
			}
			shared = reason
		}
		return shared
	}
	return ""
}

func (l effectLocations) waiverOf(steps []string) string {
	waiver := ""
	for machine, covers := range l.covers {
		if !slices.ContainsFunc(covers, func(cover effectCover) bool { return slices.Contains(steps, cover.block) }) {
			continue
		}
		switch reason := l.reasons[machine]; {
		case reason == reconciliation.RetainedAbandonment:
			return reason
		case reason == reconciliation.RetainedOperatorWaiver:
			waiver = reason
		}
	}
	return waiver
}

func (s Service) dispositionsOf(plan reconciliation.Plan, phases removalPhases, claims map[string]removalClaim) (map[string][]reconciliation.LocatedEffect, map[string]string, error) {
	locations := s.effectLocations(plan, phases)
	roles := s.survivorRoles(plan)
	effects, bases, releases := map[string][]reconciliation.LocatedEffect{}, map[string]string{}, mediaReleases(plan, claims)
	waived := waivedRoots(plan)
	for _, block := range plan.Blocks {
		claim := claims[block.ID]
		facts, _ := s.factsOf(block)
		nodes := facts.Machines(NodeOf)
		retires := len(phases.leavesWith[block.ID]) != 0
		_, bound := s.boundNeed(withWaivedRoots(block, waived))
		witnesses, waiver := s.retiredHosts(withWaivedRoots(block, waived), phases, roles), locations.waiverOf(phases.leavesWith[block.ID])
		removes := false
		for _, declared := range claim.effects {
			if !declared.ValidClaim() {
				return nil, nil, destroyInverseUnstated.Fail(
					"the removal step "+block.ID+" declares the effect "+declared.Line()+" outside the closed classes, location grammar, dispositions or reasons", "")
			}
			location, _ := reconciliation.ParseLocation(declared.Location)
			effect := declared
			if declared.Disposition.Kind == reconciliation.DispositionTakenBackBy {
				taker := takerOf(plan, block, location, claims)
				if taker == "" {
					return nil, nil, destroyInverseUnstated.Fail(
						"the removal step "+block.ID+" declares the effect "+declared.Line()+", which no other step of this removal takes back", "")
				}
				effect.Disposition.Blocks = []string{taker}
				effects[block.ID] = append(effects[block.ID], effect)
				continue
			}
			covering, reason := locations.gone(location, nodes), locations.reason(location, nodes)
			waives := slices.Contains([]string{reconciliation.RetainedOperatorWaiver, reconciliation.RetainedAbandonment}, reason)
			switch {
			case declared.Disposition.Kind == reconciliation.DispositionAbsent:
			case location.Scope == reconciliation.LocationService && retires && declared.Disposition.Kind == "" && waiver != "":
				effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: waiver}
			case location.Scope == reconciliation.LocationService && retires && declared.Disposition.Kind == "":
				effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: slices.Compact(slices.Sorted(slices.Values(phases.leavesWith[block.ID])))}
			case slices.ContainsFunc(covering, func(steps []string) bool { return slices.Contains(steps, block.ID) }):
				effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}
			case len(covering) != 0 && (retires || declared.Disposition.Kind != reconciliation.DispositionRemoved):
				effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: leavingWith(covering, phases.leavesWith[block.ID])}
			case declared.Disposition.Kind == "" && !waives && locations.witness(location, witnesses) != "":
				effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: []string{locations.witness(location, witnesses)}}
			case declared.Disposition.Kind == reconciliation.DispositionRemoved:
				effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}
			case declared.Disposition.Reason == reconciliation.RetainedNotRead && !waives && len(releasing(releases[declared.Location], block.ID)) != 0:
				effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: releasing(releases[declared.Location], block.ID)}
			case reason != "" && (declared.Disposition.Exit == "" || waives):
				effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reason}
			case declared.Disposition.Kind == "" && bound && !retires:
				effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}
			case declared.Disposition.Kind != reconciliation.DispositionRetained:
				return nil, nil, destroyInverseUnstated.Fail(
					"the removal step "+block.ID+" declares the effect "+declared.Line()+" with no disposition: its location stays, the step does not remove it, and neither the engine nor its capability names a reason it is kept", "")
			}
			if outside := slices.DeleteFunc(slices.Clone(effect.Disposition.Blocks), func(step string) bool { return slices.Contains(phases.leavesWith[block.ID], step) }); retires && len(outside) != 0 {
				return nil, nil, destroyInverseUnstated.Fail(
					"the removal step "+block.ID+" declares the effect "+declared.Line()+", which leaves with the step "+strings.Join(outside, ", ")+" while the step itself leaves with "+leavesWithList(phases.leavesWith[block.ID]), "")
			}
			removes = removes || effect.Disposition.Kind == reconciliation.DispositionRemoved
			effects[block.ID] = append(effects[block.ID], effect)
		}
		settled, basis, err := s.closedEffects(block, claim, removes, effects[block.ID], locations, nodes, phases.leavesWith[block.ID])
		if err != nil {
			return nil, nil, err
		}
		effects[block.ID] = withOutlived(settled, outlivedLines(phases.outlived, block.ID))
		if basis != "" {
			bases[block.ID] = basis
		}
	}
	return effects, bases, nil
}

func (s Service) closedEffects(block reconciliation.Block, claim removalClaim, removes bool, settled []reconciliation.LocatedEffect, locations effectLocations, nodes, leavesWith []string) ([]reconciliation.LocatedEffect, string, error) {
	custodied, err := s.custodyEffects(block, settled, locations, nodes, leavesWith)
	if err != nil {
		return nil, "", err
	}
	settled = append(settled, custodied...)
	slices.SortFunc(settled, reconciliation.CompareEffects)
	basis, err := noActionBasis(block, claim, removes)
	return settled, basis, err
}

func withOutlived(settled, lines []reconciliation.LocatedEffect) []reconciliation.LocatedEffect {
	if len(lines) == 0 {
		return settled
	}
	settled = append(settled, lines...)
	slices.SortFunc(settled, reconciliation.CompareEffects)
	return slices.CompactFunc(settled, func(a, b reconciliation.LocatedEffect) bool { return reconciliation.CompareEffects(a, b) == 0 })
}

func takerOf(plan reconciliation.Plan, step reconciliation.Block, location reconciliation.Location, claims map[string]removalClaim) string {
	var takers []string
	for _, block := range plan.Blocks {
		if block.ID != step.ID && block.Kind == location.Service && block.Object == location.Name && !claims[block.ID].takesNoAction() && slices.Contains(block.Dependencies, step.ID) {
			takers = append(takers, block.ID)
		}
	}
	if len(takers) != 1 {
		return ""
	}
	return takers[0]
}

func noActionBasis(block reconciliation.Block, claim removalClaim, removes bool) (string, error) {
	if claim.recorded != nil && claim.recorded.Answer == reconciliation.RecordedNoAction && (len(block.Impacts) != 0 || removes) {
		return "", destroyInverseUnstated.Fail(
			"the removal step "+block.ID+" froze that it takes no action while it performs an effect or removes what it placed: its capability is defective", "")
	}
	if !claim.noAction {
		return "", nil
	}
	if len(block.Impacts) != 0 || block.Relaxation != "" || removes {
		return "", destroyInverseUnstated.Fail(
			"the removal step "+block.ID+" declares it takes no action of its own while it performs an effect, is relaxed or removes what it placed: its capability is defective", "")
	}
	return reconciliation.BasisDeclared, nil
}

func mediaReleases(plan reconciliation.Plan, claims map[string]removalClaim) map[string][]string {
	releases := map[string][]string{}
	for _, block := range plan.Blocks {
		claim := claims[block.ID]
		if claim.takesNoAction() {
			continue
		}
		for _, effect := range claim.effects {
			location, err := reconciliation.ParseLocation(effect.Location)
			if err == nil && location.Scope == reconciliation.LocationMachine && ReleasedMedia(location.Machine).Equal(effect) {
				releases[effect.Location] = append(releases[effect.Location], block.ID)
			}
		}
	}
	return releases
}

func releasing(steps []string, block string) []string {
	return slices.DeleteFunc(slices.Clone(steps), func(step string) bool { return step == block })
}

func (s Service) retiredHosts(block reconciliation.Block, phases removalPhases, roles hostFates) map[string]string {
	witnesses := map[string]string{}
	if len(phases.leavesWith[block.ID]) == 0 {
		return witnesses
	}
	survives, proofs := s.survivingHosts(block, roles), phases.retirementProofs[block.ID]
	for _, machine := range s.witnessHosts(block) {
		if survives[machine] {
			continue
		}
		if len(proofs) != 0 && len(proofs[0]) != 0 && witnesses[machine] == "" {
			witnesses[machine] = proofs[0][0]
		}
		proofs = proofs[min(1, len(proofs)):]
	}
	return witnesses
}

func (l effectLocations) witness(location reconciliation.Location, witnesses map[string]string) string {
	if location.Scope != reconciliation.LocationMachine {
		return ""
	}
	return witnesses[location.Machine]
}

func leavingWith(covering [][]string, leavesWith []string) []string {
	blocks := make([]string, 0, len(covering))
	for _, steps := range covering {
		at := slices.IndexFunc(steps, func(step string) bool { return slices.Contains(leavesWith, step) })
		blocks = append(blocks, steps[max(at, 0)])
	}
	slices.Sort(blocks)
	return slices.Compact(blocks)
}

func (s Service) proveEffects(ctx context.Context, plan reconciliation.Plan, phases removalPhases, operation operationstore.Operation) error {
	remedy := "continue or replace the removal with the build that registered it"
	if operation.ID != "" {
		remedy = "continue or replace the removal " + operation.ID + " with " + registeredWith(operation.Executable)
	}
	plan = removalGraph(plan)
	if err := s.proveRelaxed(plan, remedy); err != nil {
		return err
	}
	inputs, claims := frozenInputs(plan), map[string]removalClaim{}
	for _, frozen := range plan.Blocks {
		block := frozen
		block.Inverse = nil
		removal, _, err := s.removalFor(ctx, block, operation.Executable, inputs)
		if err != nil {
			return err
		}
		claims[block.ID] = claimOf(removal)
	}
	effects, bases, err := s.dispositionsOf(plan, phases, claims)
	if err != nil {
		return destroyInverseMoved.Fail("this executable no longer states the effects of the removal plan it froze: "+firstMessage(err), remedy)
	}
	for _, block := range plan.Blocks {
		frozen := block.Inverse
		if frozen == nil {
			frozen = &reconciliation.Inverse{}
		}
		if computed := unread(claims[block.ID], bases[block.ID]); frozen.Unread != computed {
			return destroyInverseMoved.Fail(
				"the removal plan froze that the check of "+block.ID+" "+readsOf(frozen.Unread)+" its target, and this executable declares it "+readsOf(computed),
				remedy)
		}
		if slices.EqualFunc(frozen.Effects, effects[block.ID], reconciliation.LocatedEffect.Equal) && frozen.Basis == bases[block.ID] {
			continue
		}
		return destroyInverseMoved.Fail(
			"the removal plan froze for the step "+block.ID+" "+effectList(frozen.Effects)+" and "+basisOf(frozen.Basis)+", and this executable computes "+effectList(effects[block.ID])+" and "+basisOf(bases[block.ID]),
			remedy)
	}
	return nil
}

func effectList(effects []reconciliation.LocatedEffect) string {
	if len(effects) == 0 {
		return "no effects"
	}
	lines := make([]string, 0, len(effects))
	for _, effect := range effects {
		lines = append(lines, effect.Line())
	}
	return "the effects " + strings.Join(lines, "; ")
}

func basisOf(basis string) string {
	if basis == reconciliation.BasisDeclared {
		return "settles it by declaration"
	}
	return "no basis"
}

func readsOf(unread bool) string {
	if unread {
		return "does not read"
	}
	return "reads"
}
