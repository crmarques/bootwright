package hostfirewall

import (
	"context"

	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/providedledger"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var preparationSettings = []providedledger.Setting{
	{Key: "firewalld", Class: providedledger.ClassPackage, Shown: "the firewalld package"},
	{Key: "firewalld.active", Class: providedledger.ClassUnit, Shown: "the running firewalld daemon"},
	{Key: "firewalld.enabled", Class: providedledger.ClassUnit, Shown: "the enabled firewalld daemon"},
	{Key: "nftables", Class: providedledger.ClassPackage, Shown: "the nftables package"},
}

func (e FirewallEvidence) RecordedFlag() *bool {
	return e.Recorded
}

func (Capability) Adopts(block reconciliation.Block) []string {
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil || !request.Preparation {
		return nil
	}
	return []string{request.Identity.Object}
}

func preparationRemoval(request FirewallRequest) lifecycle.Removal {
	machine := request.Identity.Object
	return lifecycle.Removal{Reads: true, Description: "retain the firewalld daemon of " + machine + " and release its provided-host record",
		Effects: providedledger.Effects(machine, preparationSettings)}
}

func (c Capability) release(ctx context.Context, execution lifecycle.Execution, ledger string) (lifecycle.RunResult, reconciliation.EffectState, error) {
	unknown := reconciliation.EffectUnknown
	operation := "observe"
	if ledger == providedledger.ReleaseOperation {
		operation = "destroy"
	}
	result, request, _, err := c.run(ctx, execution, operation, true, ledger)
	if err != nil {
		return result, unknown, err
	}
	evidence, err := decodeFirewallEvidence(result.Evidence, execution.Block.RequestDigest)
	if err != nil || !evidence.Absent || !evidence.Postcondition || len(evidence.Services) != 0 || len(evidence.Restrictions) != 0 || evidence.SSHPolicy != "" || evidence.Recorded != nil ||
		!providedledger.ValidReported(evidence.Settings, preparationSettings) {
		return result, unknown, nil
	}
	recorded := providedledger.Recorded[FirewallEvidence](execution.PreviousEvidence)
	effect, removal := providedledger.Released(ledger, evidence.Ledger, recorded)
	if !removal {
		return result, unknown, nil
	}
	if providedledger.Missing(ledger, evidence.Ledger, recorded) {
		return result, unknown, providedledger.MissingRecord("firewall", request.Identity.Object, execution, func(message, remedy string) error {
			return installation.MachineRefusal(installation.Request{Identity: installation.Identity{Object: request.Identity.Object}}, firewallRecordRefused)(message, remedy)
		})
	}
	if ledger == providedledger.ReleaseOperation && effect == reconciliation.EffectCompleted {
		providedledger.Report(ctx, execution, request.Identity.Object, evidence.Settings)
	}
	return result, effect, nil
}

func (c Capability) releasePreparation(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	result, effect, err := c.release(ctx, execution, providedledger.ReleaseOperation)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	if effect != reconciliation.EffectCompleted {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, firewallUnproved.Fail("Machine/"+execution.Block.Object+" did not prove its provided-host firewall record released", "")
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: result.Evidence}, nil
}

func (c Capability) observePreparationRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	result, effect, err := c.release(ctx, execution, providedledger.InspectOperation)
	return lifecycle.Observation{Effect: effect, Outcome: reconciliation.OutcomeChanged, Evidence: result.Evidence}, err
}

func validPreparationRelease(evidence FirewallEvidence) bool {
	return evidence.Absent && evidence.Postcondition && len(evidence.Services) == 0 && len(evidence.Restrictions) == 0 && evidence.SSHPolicy == "" && evidence.Recorded == nil &&
		(evidence.Ledger == "released" || evidence.Ledger == firewallAbsent) && providedledger.ValidReported(evidence.Settings, preparationSettings)
}
