package lifecycle

import (
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type keptMode struct{ onKept, onReleased, reason string }

func (s Service) keptModes(plan reconciliation.Plan, phases removalPhases) (map[string]keptMode, error) {
	roles, waived, steps := s.survivorRoles(plan), waivedRoots(plan), s.candidateSteps(plan)
	modes := map[string]keptMode{}
	for _, block := range plan.Blocks {
		if reconciliation.IsStopGate(block.BlockDefinition) {
			continue
		}
		onKept, reason, err := s.onKept(block)
		if err != nil {
			return nil, err
		}
		seen := withWaivedRoots(block, waived)
		modes[block.ID] = keptMode{onKept: onKept, reason: reason, onReleased: s.onReleased(plan, steps, seen, phases.needs[block.ID], s.survivingHosts(seen, roles))}
	}
	return modes, nil
}

func (s Service) onKept(block reconciliation.Block) (string, string, error) {
	if capability, ok := s.capabilities.Resolve(block.Kind, block.Implementation); !ok || capability == nil {
		return "", "", engineOtherBuild.Fail("this executable provides no "+block.Implementation+" to remove the block "+block.ID+" with", "")
	}
	facts, err := s.factsOf(block)
	if err != nil {
		return "", "", err
	}
	declared, contract := facts.OnKept, contractOf(s.capabilityOf(block))
	refuse := func(why string) error {
		return engineRequestDefect.Fail("the "+block.Implementation+" capability of the step "+block.ID+" "+why, "")
	}
	switch {
	case !slices.Contains([]string{reconciliation.OnKeptUntouched, reconciliation.OnKeptRecords, reconciliation.OnKeptBlank, reconciliation.OnKeptRefuses}, declared.Mode):
		return "", "", refuse("declares no kept mode of untouched, records, blank or refuses")
	case (declared.Mode == reconciliation.OnKeptRefuses) != (declared.Reason != "") || declared.Reason != "" && !reconciliation.SafeKeptReason(declared.Reason):
		return "", "", refuse("declares a kept reason that is not one safe line beside a refusing kept mode")
	case (declared.Mode == reconciliation.OnKeptUntouched || declared.Mode == reconciliation.OnKeptBlank) && (facts.KeptOnline || contract.RetiresOffline != ""):
		return "", "", refuse("declares its removal " + declared.Mode + " on kept hosts, and also runs it while they run or with its cluster")
	case declared.Mode == reconciliation.OnKeptRefuses:
		return declared.Mode, declared.Reason, nil
	}
	mode := declared.Mode
	switch {
	case s.runsWhileKept(block, facts):
		mode = reconciliation.OnKeptOnline
	case contract.RetiresOffline != "":
		mode = reconciliation.OnKeptWithCluster
	}
	if _, removes := s.capabilityOf(block).(KeptHostRemoval); !removes && len(frozenKeptHosts(block)) != 0 && mode != reconciliation.OnKeptUntouched && mode != reconciliation.OnKeptWithCluster {
		return "", "", refuse("takes its removal back " + mode + " on kept hosts, and states no removal while they stay")
	}
	return mode, "", nil
}

func (s Service) ridesCluster(block reconciliation.Block) bool {
	return contractOf(s.capabilityOf(block)).RetiresOffline != ""
}

func (s Service) runsWhileKept(block reconciliation.Block, facts Facts) bool {
	rows := s.keptNeeds(block, frozenKeptHosts(block))
	if len(rows) == 0 {
		return facts.KeptOnline
	}
	return slices.ContainsFunc(rows, func(row reconciliation.HostNeed) bool { return row.Power == reconciliation.PowerOn })
}

func (s Service) onReleased(plan reconciliation.Plan, steps map[string]candidateStep, block reconciliation.Block, need string, survives map[string]bool) string {
	if need == "" {
		return reconciliation.OnReleasedLeaves
	}
	mode := reconciliation.OnReleasedLeaves
	for _, machine := range s.witnessHosts(block) {
		if survives[machine] {
			continue
		}
		met, erased := false, true
		for _, candidate := range plan.Blocks {
			if candidate.ID == block.ID || reconciliation.IsStopGate(candidate.BlockDefinition) || !s.meetsNeed(steps[candidate.ID], candidate, block, need, machine) {
				continue
			}
			met, erased = true, erased && s.erases(steps[candidate.ID], candidate, block, need, machine)
		}
		switch {
		case !met:
			return reconciliation.OnReleasedRefuses
		case erased:
			mode = reconciliation.OnReleasedErase
		}
	}
	return mode
}

func (s Service) erases(step candidateStep, candidate, block reconciliation.Block, need, machine string) bool {
	if step.retiresHost(candidate, block, need, machine) {
		return !slices.ContainsFunc(relaxedLoci(candidate), func(part reconciliation.RelaxedLocus) bool {
			return part.Machine == machine && part.Method == EraseRetain
		})
	}
	return slices.Contains([]string{reconciliation.CoverageRootErased, reconciliation.CoverageRootCleared, reconciliation.CoverageDataDisks}, step.coverage)
}

func withModes(inverse *reconciliation.Inverse, mode keptMode) *reconciliation.Inverse {
	if mode == (keptMode{}) {
		return inverse
	}
	if inverse == nil {
		inverse = &reconciliation.Inverse{}
	}
	inverse.OnKept, inverse.OnReleased, inverse.KeptReason = mode.onKept, mode.onReleased, mode.reason
	return inverse
}

func proveModes(plan reconciliation.Plan, modes map[string]keptMode, remedy string) error {
	for _, block := range plan.Blocks {
		if reconciliation.IsStopGate(block.BlockDefinition) {
			continue
		}
		frozen := keptMode{}
		if block.Inverse != nil {
			frozen = keptMode{onKept: block.Inverse.OnKept, onReleased: block.Inverse.OnReleased, reason: block.Inverse.KeptReason}
		}
		if computed := modes[block.ID]; frozen != computed {
			return destroyInverseMoved.Fail(
				"the removal plan froze that the step "+block.ID+" is taken back "+modeLine(frozen)+", and this executable computes "+modeLine(computed),
				remedy)
		}
	}
	return nil
}

func modeLine(mode keptMode) string {
	if mode.onKept == "" && mode.onReleased == "" {
		return "in no kept or released mode"
	}
	line := factOrNone(mode.onKept) + " while its hosts stay and " + factOrNone(mode.onReleased) + " when they are released"
	if mode.reason != "" {
		line += " (" + mode.reason + ")"
	}
	return line
}

func (m keptMode) removesOnKept() bool {
	return slices.Contains([]string{reconciliation.OnKeptRecords, reconciliation.OnKeptBlank, reconciliation.OnKeptOnline}, m.onKept)
}

func (s Service) liveKept(block reconciliation.Block) (keptMode, error) {
	onKept, reason, err := s.onKept(block)
	return keptMode{onKept: onKept, reason: reason}, err
}

func (s Service) recordAnswer(block reconciliation.Block, mode keptMode, read RemovalRecords, fate HostFate) (string, error) {
	if !mode.removesOnKept() {
		return "", nil
	}
	kept, removes := s.capabilityOf(block).(KeptHostRemoval)
	if !removes {
		return "", engineRequestDefect.Fail("the "+block.Implementation+" capability of the step "+block.ID+" takes its removal back "+mode.onKept+" on kept hosts, and states no removal while they stay", "")
	}
	return kept.KeptHostsRefusal(block, read, fate).Refusal(), nil
}

func (s Service) rereadRefusal(block reconciliation.Block, read func() (RemovalRecords, error)) (string, error) {
	reader, reads := s.capabilityOf(block).(DiskRereading)
	if !reads {
		return "", nil
	}
	records, err := read()
	if err != nil {
		return "", err
	}
	return reader.RereadRefusal(block, records), nil
}
