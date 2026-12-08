package lifecycle

import (
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

const WithdrawsAccessImpact = reconciliation.WithdrawsAccessImpact

func (s Service) custodyEffects(block reconciliation.Block, settled []reconciliation.LocatedEffect, locations effectLocations, nodes, leavesWith []string) ([]reconciliation.LocatedEffect, error) {
	if reconciliation.IsStopGate(block.BlockDefinition) {
		return nil, nil
	}
	outputs, err := s.declaredOutputs(block)
	if err != nil {
		return nil, err
	}
	effects := make([]reconciliation.LocatedEffect, 0, len(outputs))
	for _, output := range outputs {
		object := reconciliation.CustodyObject(block.ID, output.Name)
		disposition, gone := goneWith(output.Location, settled)
		if location, _ := reconciliation.ParseLocation(output.Location); !gone {
			if covering := locations.gone(location, nodes); len(covering) != 0 {
				disposition, gone = reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: leavingWith(covering, leavesWith)}, true
			}
		}
		if gone && disposition.Kind == reconciliation.DispositionLeavesWith && len(leavesWith) != 0 &&
			slices.ContainsFunc(disposition.Blocks, func(step string) bool { return !slices.Contains(leavesWith, step) }) {
			disposition.Blocks = slices.Compact(slices.Sorted(slices.Values(leavesWith)))
		}
		if !gone {
			effects = append(effects, reconciliation.RemovedEffect(reconciliation.EffectData, output.Location, object))
			continue
		}
		effects = append(effects, reconciliation.LocatedEffect{Class: reconciliation.EffectCredential, Location: output.Location, Object: object, Disposition: disposition})
	}
	return effects, nil
}

func goneWith(location string, settled []reconciliation.LocatedEffect) (reconciliation.Disposition, bool) {
	var blocks []string
	found := false
	for _, effect := range settled {
		if effect.Location != location || reconciliation.IsCustody(effect) {
			continue
		}
		found = true
		switch effect.Disposition.Kind {
		case reconciliation.DispositionRemoved, reconciliation.DispositionAbsent, reconciliation.DispositionTakenBackBy:
		case reconciliation.DispositionLeavesWith:
			blocks = append(blocks, effect.Disposition.Blocks...)
		default:
			return reconciliation.Disposition{}, false
		}
	}
	if !found {
		return reconciliation.Disposition{}, false
	}
	if len(blocks) == 0 {
		return reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}, true
	}
	return reconciliation.Disposition{Kind: reconciliation.DispositionLeavesWith, Blocks: slices.Compact(slices.Sorted(slices.Values(blocks)))}, true
}

func withdrawnAccess(effects []reconciliation.LocatedEffect) []string {
	var entries []string
	for _, effect := range effects {
		if entry, custodied := reconciliation.CustodyEntryOf(effect); custodied && effect.Class == reconciliation.EffectData {
			entries = append(entries, entry)
		}
	}
	return entries
}

func (s Service) accessImpacts(block reconciliation.Block, effects []reconciliation.LocatedEffect, contextName string) []string {
	var impacts []string
	for _, effect := range effects {
		entry, custodied := reconciliation.CustodyEntryOf(effect)
		if !custodied || effect.Class != reconciliation.EffectData {
			continue
		}
		impact := WithdrawsAccessImpact + " " + entry
		if command := s.exportOf(block, entry, effect.Location, contextName); command != "" {
			impact += exportLead + command + ")"
		}
		impacts = append(impacts, impact)
	}
	return impacts
}

const exportLead = " (export it first with "

func (s Service) exportOf(block reconciliation.Block, entry, location, contextName string) string {
	bound, found := s.capabilities.Resolve(block.Kind, block.Implementation)
	if !found || bound == nil {
		return ""
	}
	_, name, _ := strings.Cut(entry, "/")
	output, _ := bound.Contract().Output(name)
	return ExportCommand(contextName, output, location, block.Object)
}

// ExportCommand is the complete command revealing a custodied output, or empty.
func ExportCommand(contextName string, output capability.Output, location, object string) string {
	if output.Reveal == "" {
		return ""
	}
	if contextName == "" {
		contextName = "<context>"
	}
	name := object
	if parsed, err := reconciliation.ParseLocation(location); err == nil && (parsed.Scope == reconciliation.LocationCluster || parsed.Scope == reconciliation.LocationService) {
		name = parsed.Name
	}
	command := "bootwright " + output.Reveal + " --context " + contextName + " --name " + name
	if output.RevealFlag != "" {
		command += " --" + output.RevealFlag + " " + object
	}
	return command
}

func exportOfImpact(impact string) (string, string, bool) {
	rest, found := strings.CutPrefix(impact, WithdrawsAccessImpact+" ")
	if !found {
		return "", "", false
	}
	entry, tail, _ := strings.Cut(rest, " ")
	command, exported := strings.CutPrefix(" "+tail, exportLead)
	if !exported {
		return entry, "", true
	}
	return entry, strings.TrimSuffix(command, ")"), true
}

func accessWarnings(plan reconciliation.Plan) []diagnostics.Diagnostic {
	var warnings []diagnostics.Diagnostic
	for _, block := range plan.Blocks {
		for _, impact := range block.Impacts {
			if entry, command, found := exportOfImpact(impact); found {
				remedy := "keep this context while the access is needed; no command exports it"
				if command != "" {
					remedy = "export it first with " + command + ", or keep this context while the access is needed"
				}
				warnings = append(warnings, warned(planAccessOutlivesDestroy,
					"this destroy withdraws "+entry+" from custody while the effect it opens stays", remedy))
			}
		}
	}
	for _, entry := range plan.Withdraws {
		warnings = append(warnings, warned(planAccessOutlivesDestroy,
			"this destroy withdraws "+entry+" from custody, whose producer this plan does not hold",
			"export it first if it is still needed"))
	}
	return warnings
}
