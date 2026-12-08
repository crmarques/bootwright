package networking

import (
	"context"
	"encoding/json"
	"fmt"

	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/addons/clusterobjects/driver"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func (c Capability) run(ctx context.Context, execution lifecycle.Execution, operation string) (lifecycle.RunResult, Request, error) {
	return c.runRemoval(ctx, execution, operation, false)
}

func (c Capability) runRemoval(ctx context.Context, execution lifecycle.Execution, operation string, removal bool) (lifecycle.RunResult, Request, error) {
	request, err := DecodeRequest(execution.Block.Request)
	if err != nil {
		return lifecycle.RunResult{}, request, err
	}
	config := driver.Config{Implementation: Implementation, Variable: "bootwright_cluster_network", EvidenceVersion: EvidenceVersion, Placement: request.Placement, Tool: evidence.InstalledTool{Kind: request.Tool.Kind, Compatibility: request.Tool.Compatibility, Version: request.Tool.Version, Executable: "oc"}, Deadline: request.Bound().Deadline(), ProducedInput: request.ProducedInputs[0], Removal: removal}
	result, err := driver.Run(ctx, c.runner, execution, operation, config)
	return result, request, err
}

func (Capability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	request, err := DecodeRequest(definition.Request)
	return request.Bound(), err
}
func (c Capability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	result, request, err := c.run(ctx, execution, "apply")
	safe := driver.SafeEvidence(result.Evidence, execution.Block.RequestDigest, EvidenceVersion)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err), Evidence: safe}, err
	}
	program, err := request.Objects()
	if err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown, Evidence: safe}, err
	}
	effect, err := driver.Effect(result.Evidence, program, execution.Block.RequestDigest, EvidenceVersion)
	if err != nil || effect != reconciliation.EffectCompleted {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown, Evidence: safe}, fmt.Errorf("cluster network adapter did not prove completion")
	}
	outcome, usable := result.Outcome, result.Outcome.Settled()
	if !usable {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown, Evidence: safe}, fmt.Errorf("cluster network adapter returned unknown outcome")
	}
	return lifecycle.Result{Outcome: outcome, Evidence: safe}, nil
}
func (c Capability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	result, request, err := c.run(ctx, execution, "observe")
	safe := driver.SafeEvidence(result.Evidence, execution.Block.RequestDigest, EvidenceVersion)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown, Evidence: safe}, err
	}
	program, err := request.Objects()
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown, Evidence: safe}, err
	}
	effect, err := driver.Effect(result.Evidence, program, execution.Block.RequestDigest, EvidenceVersion)
	if err != nil {
		effect = reconciliation.EffectUnknown
	}
	return lifecycle.Observation{Effect: effect, Evidence: safe}, nil
}
func (c Capability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return lifecycle.Removal{Reads: false, Description: "retire secondary networks with " + r.Cluster + "; their objects leave with the cluster's nodes", Impacts: []string{},
		Effects: []reconciliation.LocatedEffect{reconciliation.RetainedEffect(reconciliation.EffectConfiguration, reconciliation.LocationCluster+"/"+r.Cluster, "the secondary-network objects of "+r.Cluster, reconciliation.RetainedOutlivesContext)}}, nil
}

func (Capability) Facts(reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.KeptAs(reconciliation.OnKeptRecords), KeptOnline: true}, nil
}

func (Capability) KeptHostsRefusal(block reconciliation.Block, records lifecycle.RemovalRecords, _ lifecycle.HostFate) lifecycle.KeptHostAnswer {
	return driver.KeptRefusal(records, block.RequestDigest, EvidenceVersion)
}

func (c Capability) KeptHostsRemoval(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	program, err := r.Objects()
	if err != nil {
		return lifecycle.Removal{}, err
	}
	location := reconciliation.LocationCluster + "/" + r.Cluster
	removal := driver.OnlineRemoval(program, location, "the secondary networks of "+r.Cluster,
		"revert the node network configuration of running cluster "+r.Cluster+" on each node, then delete its secondary-network objects by their recorded uids", nodeState(program, location))
	reverts := []string{}
	for _, revert := range program.Reverts {
		for _, target := range revert.Enacted {
			reverts = append(reverts, "revert "+driver.Label(revert.Object)+" on "+target.Subject+" and wait until it is enacted, then delete it")
		}
	}
	removal.Impacts = append(reverts, removal.Impacts...)
	return removal, nil
}

func nodeState(program co.Program, location string) []reconciliation.LocatedEffect {
	effects := []reconciliation.LocatedEffect{}
	for _, revert := range program.Reverts {
		for _, target := range revert.Enacted {
			effects = append(effects, reconciliation.RemovedEffect(reconciliation.EffectHostSetting, location,
				"the interface configuration "+driver.Label(revert.Object)+" applied on "+target.Subject))
		}
	}
	return effects
}
func (c Capability) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Result{}, err
	}
	if driver.Kept(e.Block) {
		result, _, err := c.run(ctx, e, "destroy")
		return driver.Destroyed(e, result, err, EvidenceVersion)
	}
	if _, err := DecodeRequest(e.Block.Request); err != nil {
		return lifecycle.Result{}, err
	}
	data, err := driver.Retirement(e.Block.RequestDigest, EvidenceVersion)
	return lifecycle.Result{Outcome: reconciliation.OutcomeUnchanged, Evidence: data}, err
}
func (c Capability) ObserveRemoval(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	if driver.Kept(e.Block) {
		result, _, err := c.runRemoval(ctx, e, "observe", true)
		return driver.RemovalObserved(e, result, err, EvidenceVersion)
	}
	result, err := c.Destroy(ctx, e)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: result.Evidence}, nil
}
func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	e, err := driver.DecodeEvidence(data, block.RequestDigest, EvidenceVersion)
	if err != nil {
		return err
	}
	if e.Retired != (verb == reconciliation.Destroy) {
		return fmt.Errorf("cluster network evidence records the effect of another verb")
	}
	return nil
}
func (c Capability) Quiescent(ctx context.Context, p lifecycle.Probe) (lifecycle.Quiescence, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Quiescence{}, err
	}
	if _, err := DecodeRequest(p.Block.Request); err != nil {
		return lifecycle.Quiescence{}, err
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "secondary networks retire with their cluster"}, nil
}
func (c Capability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	if verb == reconciliation.Destroy {
		return lifecycle.Unresolved{}, false
	}
	if _, err := DecodeRequest(block.Request); err != nil {
		return lifecycle.Unresolved{}, false
	}
	e, err := driver.DecodeEvidence(data, block.RequestDigest, EvidenceVersion)
	if err != nil {
		return lifecycle.Unresolved{}, false
	}
	for _, object := range e.Observations {
		if object.Ownership == co.Foreign {
			return lifecycle.Unresolved{Cause: lifecycle.UnknownForeign, Subject: object.Kind + "/" + object.Name, Reason: object.Kind + "/" + object.Name + " is foreign", Remedy: "destroy and apply again"}, true
		}
	}
	for _, object := range e.Observations {
		if object.Ownership == co.Unknown {
			return lifecycle.Unresolved{Cause: lifecycle.UnknownUnanswered, Subject: object.Kind + "/" + object.Name, Reason: object.Kind + "/" + object.Name + " could not be read", Remedy: "let the cluster's API answer its reads, then repeat apply, which observes it again"}, true
		}
	}
	return lifecycle.Unresolved{Cause: lifecycle.UnknownContradictory, Subject: "the secondary network objects", Reason: "secondary network objects or readiness remain unproven", Remedy: "repeat apply to inspect the node enactments and network conditions"}, true
}

func (Capability) FieldCoverage() []lifecycle.FieldCoverage { return nil }
