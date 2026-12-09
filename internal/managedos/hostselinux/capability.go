package hostselinux

import (
	"context"
	"encoding/json"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

const evidenceLimit = 4096

type Capability struct{ runner Runner }

func New(runner Runner) Capability { return Capability{runner: runner} }

type Evidence struct {
	Changed       bool   `json:"changed"`
	Postcondition bool   `json:"postcondition"`
	Prior         *Prior `json:"prior,omitempty"`
	Rebooted      bool   `json:"rebooted"`
	Request       string `json:"request"`
	State         string `json:"state"`
	Version       string `json:"version"`
}

type Prior struct {
	KernelArguments []string `json:"kernelArguments"`
	Mode            *string  `json:"mode"`
	Policy          *string  `json:"policy"`
	Runtime         string   `json:"runtime"`
}

func (p *Prior) enforcedAlready() bool {
	return p.Mode != nil && *p.Mode == "enforcing" && p.Policy != nil && *p.Policy == "targeted" && p.Runtime == "enforcing" && len(p.KernelArguments) == 0
}

func carriedPrior(current json.RawMessage, previous json.RawMessage) json.RawMessage {
	evidence, err := reconciliation.DecodeEvidence[Evidence](current, evidenceLimit, "managed SELinux")
	if err != nil || evidence.Prior != nil && !evidence.Prior.enforcedAlready() || len(previous) == 0 {
		return current
	}
	earlier, err := reconciliation.DecodeEvidence[Evidence](previous, evidenceLimit, "managed SELinux")
	if err != nil || earlier.Prior == nil || evidence.Prior != nil && earlier.Prior.enforcedAlready() || earlier.Request != evidence.Request {
		return current
	}
	evidence.Prior = earlier.Prior
	data, err := reconciliation.Freeze(evidence, "managed SELinux")
	if err != nil {
		return current
	}
	return data
}

func (Capability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	var plan lifecycle.CapabilityPlan
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if input.Preparation != nil {
		return plan, nil
	}
	if input.State == nil {
		return plan, requestInvalid.Fail("managed SELinux planning requires compiled state", "")
	}
	catalog := input.State.Effective()
	for _, object := range catalog.OfKind(api.Machine) {
		if !machine.ManagedSELinuxHost(object, catalog, input.Controller) {
			continue
		}
		placement, err := machine.PlacementFor(object, input.Controller)
		if err != nil {
			return plan, err
		}
		id := Identity{Block: BlockID(object.Name()), Context: input.Context.Name, Object: object.Name()}
		data, err := reconciliation.Freeze(Request{Identity: id, Placement: placement, Budgets: hostBudgets, Version: Version}, "managed SELinux")
		if err != nil {
			return plan, err
		}
		if _, err := decodeRequest(data); err != nil {
			return plan, err
		}
		description := "make " + id.Object + " enforce the targeted SELinux policy"
		impacts := []string{"set SELinux on " + id.Object + " to enforcing with the targeted policy, relabeling and rebooting it when SELinux was disabled or used another policy"}
		if input.Verb == reconciliation.Destroy {
			description, impacts = retentionDescription(id.Object), nil
		}
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{
			ID: id.Block, Description: description, Stage: reconciliation.StageMachines,
			Kind: string(api.Machine), Object: id.Object, Family: machine.SELinuxFamily,
			Implementation: Implementation, ContentDigest: ContentDigest(), Request: data,
			Requires: []reconciliation.ObjectRef{{Kind: string(api.Machine), Object: id.Object, Family: machine.HardwareFamily}}, Impacts: impacts,
		})
		plan.Secrets = append(plan.Secrets, placement.SecretReferences()...)
	}
	plan.Secrets = lifecycle.SecretNames(plan.Secrets...)
	return plan, nil
}

func (Capability) Claimed(catalog api.Catalog) []string {
	controller := machine.ControllerName(catalog)
	var objects []string
	for _, object := range catalog.OfKind(api.Machine) {
		if machine.ManagedSELinuxHost(object, catalog, controller) {
			objects = append(objects, object.Identity())
		}
	}
	return objects
}

func (Capability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := decodeBlock(block)
	if err != nil {
		return err
	}
	return request.Placement.ProveHostPin(contextName, material)
}

func (Capability) SecretReferences(block reconciliation.Block) ([]string, error) {
	request, err := decodeBlock(block)
	return request.Placement.SecretReferences(), err
}

func (Capability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := decodeBlock(block)
	return request.Placement.SecretClasses(), err
}

func (c Capability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	result, state, err := c.run(ctx, execution, "apply")
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	if state != reconciliation.EffectCompleted || !result.Outcome.Settled() {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, selinuxUnproved.Fail("Machine/"+execution.Block.Object+" did not prove SELinux enforcing the targeted policy", "")
	}
	return lifecycle.Result{Outcome: result.Outcome, Evidence: carriedPrior(result.Evidence, execution.PreviousEvidence)}, nil
}

func (c Capability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	result, state, err := c.run(ctx, execution, "observe")
	return lifecycle.Observation{Effect: state, Outcome: reconciliation.OutcomeUnchanged, Evidence: carriedPrior(result.Evidence, execution.PreviousEvidence)}, err
}

func (Capability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	request, err := decodeRequest(definition.Request)
	apply, observe := request.bound("apply"), request.bound("observe")
	if observe.Deadline() > apply.Deadline() {
		return observe, err
	}
	return apply, err
}

func (c Capability) run(ctx context.Context, execution lifecycle.Execution, operation string) (lifecycle.RunResult, reconciliation.EffectState, error) {
	unknown := reconciliation.EffectUnknown
	request, err := decodeBlock(execution.Block)
	if err != nil {
		return lifecycle.RunResult{}, unknown, err
	}
	if c.runner == nil || execution.ApplyOperation == "" {
		return lifecycle.RunResult{}, unknown, requestInvalid.Fail("managed SELinux requires its adapter and original apply identity", "")
	}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{
		Implementation: Implementation, Operation: operation, Variable: "bootwright_host_selinux",
		Canonical: execution.Block.Request, Placement: request.Placement, Deadline: request.bound(operation).Deadline(),
		Refusals: refusals(request),
	}))
	if err != nil {
		return result, unknown, err
	}
	evidence, err := reconciliation.DecodeEvidence[Evidence](result.Evidence, evidenceLimit, "managed SELinux")
	if err != nil || evidence.Version != EvidenceVersion || evidence.Request != execution.Block.RequestDigest || operation == "apply" && evidence.Prior == nil {
		return result, unknown, nil
	}
	return result, effectOf(evidence, operation), nil
}

func effectOf(evidence Evidence, operation string) reconciliation.EffectState {
	switch evidence.State {
	case "absent", "partial":
		if evidence.Changed || evidence.Postcondition || evidence.Rebooted {
			return reconciliation.EffectUnknown
		}
		if evidence.State == "absent" {
			return reconciliation.EffectNoEffect
		}
		return reconciliation.EffectPartial
	case "complete":
		if !evidence.Postcondition || operation == "observe" && (evidence.Changed || evidence.Rebooted) {
			return reconciliation.EffectPartial
		}
		return reconciliation.EffectCompleted
	}
	return reconciliation.EffectUnknown
}

func (Capability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	request, err := decodeBlock(block)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return lifecycle.Removal{Reads: false, Description: retentionDescription(request.Identity.Object), Effects: effects(request.Identity.Object), TakesNoAction: true}, nil
}

func (Capability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.KeptAs(reconciliation.OnKeptUntouched)}.Of(lifecycle.Prepares, block.Object), nil
}

func retentionDescription(machine string) string {
	return "retain SELinux enforcing the targeted policy on " + machine
}

func (Capability) Quiescent(ctx context.Context, _ lifecycle.Probe) (lifecycle.Quiescence, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Quiescence{State: lifecycle.Unproved}, err
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "removal retains the Machine and its SELinux state"}, nil
}

func (Capability) Destroy(_ context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, lifecycle.DeclaredRemovalDefect(execution.Block)
}

func (Capability) ObserveRemoval(_ context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, lifecycle.DeclaredRemovalDefect(execution.Block)
}

func (Capability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	request, err := decodeBlock(block)
	if verb != reconciliation.Apply || err != nil || len(data) == 0 {
		return lifecycle.Unresolved{}, false
	}
	subject := "the SELinux state of Machine " + block.Object
	if _, err := reconciliation.DecodeEvidence[Evidence](data, evidenceLimit, "managed SELinux"); err != nil {
		cause := lifecycle.Undecodable(subject, err)
		cause.Host = lifecycle.PlacedOn(request.Placement)
		return cause.Unresolved(), true
	}
	return lifecycle.Drifted(verb, subject, lifecycle.PlacedOn(request.Placement),
		selinuxUnproved.Fail("Machine/"+block.Object+" did not prove SELinux enforcing the targeted policy", "check getenforce, sestatus and "+RecordPath+" on the host before repeating the operation"))
}

func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	if _, err := decodeBlock(block); err != nil {
		return err
	}
	mismatch := selinuxUnproved.Fail("Machine/"+block.Object+" holds managed SELinux evidence that does not match its request", "")
	if verb != reconciliation.Apply {
		if len(data) != 0 {
			return mismatch
		}
		return nil
	}
	evidence, err := reconciliation.DecodeEvidence[Evidence](data, evidenceLimit, "managed SELinux")
	if err != nil || evidence.Version != EvidenceVersion || evidence.Request != block.RequestDigest || evidence.State != "complete" || !evidence.Postcondition {
		return mismatch
	}
	return nil
}

func (Capability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{{Machine: block.Object, Use: capability.Placed}}, nil
}

func effects(machine string) []reconciliation.LocatedEffect {
	root := "machine/" + machine + "/root"
	return []reconciliation.LocatedEffect{
		{Class: reconciliation.EffectHostSetting, Location: root, Object: "SELinux enforcing the targeted policy in /etc/selinux/config, the kernel arguments and the file labels",
			Disposition: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOperatorHost}},
	}
}

func (Capability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}

func (Capability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.Machine)
}
