package instance

import (
	"context"
	"fmt"
	"slices"

	"github.com/crmarques/bootwright/internal/addons"
	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/addons/clusterobjects/driver"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type Capability struct {
	runner   Runner
	registry addons.Registry
	facts    ClusterFacts
}

func (Capability) ClientTools(reconciliation.Block) []string {
	return []string{"openshift-clients"}
}

func New(runner Runner, registry addons.Registry, facts ClusterFacts) Capability {
	return Capability{runner: runner, registry: registry, facts: facts}
}

func (c Capability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	if input.State == nil {
		return lifecycle.CapabilityPlan{}, fmt.Errorf("add-on planning needs compiled state")
	}
	assessed := c.assess(input.State)
	if len(assessed.refusals) > 0 {
		return lifecycle.CapabilityPlan{}, addonBindingInvalid.Fail("selected add-on cannot be realized", "select a built-in package")
	}
	selected, issues := assessed.selected, assessed.issues
	if !assessed.instanced {
		selected, issues = addons.Instances(input.State.Effective(), c.registry)
	}
	if len(issues) > 0 {
		return lifecycle.CapabilityPlan{}, addonBindingInvalid.Fail(issues[0].Issue.Message, "correct the add-on binding")
	}
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}, Secrets: []string{}}
	if len(selected) == 0 {
		return plan, nil
	}
	controllerName, err := lifecycle.ControllerMachine(input.State.Effective())
	if err != nil {
		return plan, err
	}
	if input.Controller != "" && input.Controller != controllerName {
		return plan, addonControllerDiffers.Fail("add-on controller differs from the operation controller", "correct the controller selection")
	}
	if c.facts == nil {
		return plan, addonFactsUnavailable.Fail("add-on cluster facts are unavailable", "")
	}
	for index, selection := range selected {
		rendered, known := assessed.renders[index]
		if !known {
			rendered.request, rendered.requires, rendered.err = Render(selection, c.facts(input.State.Effective(), selection.Instance.Cluster), controllerName)
		}
		request, requires, err := rendered.request, rendered.requires, rendered.err
		if err != nil {
			return plan, unrenderableRefusal(selection, err)
		}
		if err := validatePlacements(request, input.State.Effective()); err != nil {
			return plan, err
		}
		data, err := rendered.data, rendered.canonical
		if !known {
			data, err = request.Canonical()
		}
		if err != nil {
			return plan, unrenderableRefusal(selection, err)
		}
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{ID: BlockID(request.Package, request.Cluster), Description: "install add-on " + request.Package + " on " + request.Cluster, Stage: reconciliation.StageAddOns, Requires: requires, Impacts: []string{"install-addon " + request.Package + " " + request.Cluster}, Groups: groups(request), Kind: Kind, Object: Object(request.Cluster, request.Package), Implementation: Implementation, ContentDigest: ContentDigest(), Request: data})
		if input.Verb == reconciliation.Destroy {
			index := len(plan.Definitions) - 1
			removal, err := c.Removal(ctx, reconciliation.Block{BlockDefinition: plan.Definitions[index]})
			if err != nil {
				return plan, err
			}
			plan.Definitions[index].Description = removal.Description
			plan.Definitions[index].Impacts = removal.Impacts
			plan.Definitions[index].Groups = removal.Groups
		}
		plan.Secrets = append(plan.Secrets, request.Secrets...)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}
func groups(request Request) []reconciliation.Group {
	return []reconciliation.Group{{ID: "install-addon", Description: "install and check add-on " + request.Package, Machines: []string{request.Placement.Machine}}}
}
func (c Capability) ProducedInputs(block reconciliation.Block) ([]lifecycle.ProducedInput, error) {
	request, err := DecodeRequest(block.Request)
	return request.ProducedInputs, err
}
func (c Capability) HostObject(block reconciliation.Block) (reconciliation.ObjectRef, error) {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return reconciliation.ObjectRef{}, err
	}
	return reconciliation.ObjectRef{Kind: "OpenShiftCluster", Object: request.Cluster}, nil
}
func (c Capability) StageTail(block reconciliation.BlockDefinition) (reconciliation.ObjectRef, bool, error) {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return reconciliation.ObjectRef{}, false, err
	}
	cluster := reconciliation.ObjectRef{Kind: "OpenShiftCluster", Object: request.Cluster, Family: reconciliation.EveryBlock}
	if request.Descriptor != "" {
		return cluster, false, nil
	}
	pkg, ok := c.registry.Find(request.Package)
	return cluster, ok && pkg.Last, nil
}
func (c Capability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	effects, err := addonEffects(request)
	return lifecycle.Removal{Reads: false, Description: "retire add-on " + request.Package + " with " + request.Cluster + "; its objects and placed Secrets leave with the cluster's nodes", Impacts: []string{},
		Effects: effects}, err
}

func addonEffects(request Request) ([]reconciliation.LocatedEffect, error) {
	location := reconciliation.LocationCluster + "/" + request.Cluster
	effects := []reconciliation.LocatedEffect{reconciliation.RetainedEffect(reconciliation.EffectConfiguration, location, "the objects of add-on "+request.Package, reconciliation.RetainedOutlivesContext)}
	program, err := request.Objects()
	if err != nil {
		return nil, err
	}
	for _, step := range program.Steps {
		if step.Place != nil {
			effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectCredential, location, "the Secret "+step.Place.Namespace+"/"+step.Place.Name+" add-on "+request.Package+" placed", reconciliation.RetainedOutlivesContext))
		}
	}
	slices.SortFunc(effects, reconciliation.CompareEffects)
	return slices.CompactFunc(effects, func(a, b reconciliation.LocatedEffect) bool { return reconciliation.CompareEffects(a, b) == 0 }), nil
}

func (Capability) Facts(reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.KeptAs(reconciliation.OnKeptRecords)}, nil
}

func (Capability) KeptHostsRefusal(reconciliation.Block, lifecycle.RemovalRecords, lifecycle.HostFate) lifecycle.KeptHostAnswer {
	return lifecycle.RefusedOnKeptHosts("online removal of an add-on instance stays parked until its review")
}

func (c Capability) KeptHostsRemoval(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	program, err := request.Objects()
	if err != nil {
		return lifecycle.Removal{}, err
	}
	location := reconciliation.LocationCluster + "/" + request.Cluster
	return driver.OnlineRemoval(program, location, "add-on "+request.Package,
		"delete the objects of add-on "+request.Package+" from running cluster "+request.Cluster+" by their recorded uids", driver.OLMRetained(program, location)), nil
}
func (c Capability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	result, request, err := c.run(ctx, execution, "apply")
	safe := driver.SafeEvidence(result.Evidence, execution.Block.RequestDigest, EvidenceVersion)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err), Evidence: safe}, err
	}
	effect, err := effectOf(result.Evidence, request, execution.Block.RequestDigest)
	if err != nil || effect != reconciliation.EffectCompleted {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown, Evidence: safe}, addonCompletionUnproved.Fail("add-on adapter did not prove completion", "repeat apply to observe its objects")
	}
	outcome, usable := result.Outcome, result.Outcome.Settled()
	if !usable {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown, Evidence: safe}, addonOutcomeUnknown.Fail("add-on adapter returned an unknown outcome", "")
	}
	return lifecycle.Result{Outcome: outcome, Evidence: result.Evidence}, nil
}
func (c Capability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	result, request, err := c.run(ctx, execution, "observe")
	result.Evidence = driver.SafeEvidence(result.Evidence, execution.Block.RequestDigest, EvidenceVersion)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown, Evidence: result.Evidence}, err
	}
	effect, err := effectOf(result.Evidence, request, execution.Block.RequestDigest)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown, Evidence: result.Evidence}, nil
	}
	return lifecycle.Observation{Effect: effect, Evidence: result.Evidence}, nil
}
func (c Capability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Result{}, err
	}
	if driver.Kept(execution.Block) {
		result, _, err := c.run(ctx, execution, "destroy")
		return driver.Destroyed(execution, result, err, EvidenceVersion)
	}
	if _, err := DecodeRequest(execution.Block.Request); err != nil {
		return lifecycle.Result{}, err
	}
	data, err := retirement(execution.Block.RequestDigest)
	return lifecycle.Result{Outcome: reconciliation.OutcomeUnchanged, Evidence: data}, err
}
func (c Capability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	if driver.Kept(execution.Block) {
		result, _, err := c.runRemoval(ctx, execution, "observe", true)
		return driver.RemovalObserved(execution, result, err, EvidenceVersion)
	}
	result, err := c.Destroy(ctx, execution)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: result.Evidence}, nil
}
func (c Capability) Quiescent(ctx context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Quiescence{}, err
	}
	if _, err := DecodeRequest(probe.Block.Request); err != nil {
		return lifecycle.Quiescence{}, err
	}
	if driver.Kept(probe.Block) {
		return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "add-on objects are deleted only by the uids their apply recorded"}, nil
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "add-on objects are retired with their cluster"}, nil
}
func (c Capability) run(ctx context.Context, execution lifecycle.Execution, operation string) (lifecycle.RunResult, Request, error) {
	return c.runRemoval(ctx, execution, operation, false)
}

func (c Capability) runRemoval(ctx context.Context, execution lifecycle.Execution, operation string, removal bool) (lifecycle.RunResult, Request, error) {
	request, err := DecodeRequest(execution.Block.Request)
	if err != nil {
		return lifecycle.RunResult{}, request, err
	}
	if request.Descriptor != "" {
		if err := validateAuthoredObjects(request); err != nil {
			return lifecycle.RunResult{}, request, err
		}
	}
	program, err := request.Objects()
	if err != nil {
		return lifecycle.RunResult{}, request, err
	}
	placements := []co.SecretPlacement{}
	for _, step := range program.Steps {
		if step.Place != nil {
			placements = append(placements, step.Place.SecretPlacement)
		}
	}
	result, err := driver.Run(ctx, c.runner, execution, operation, driver.Config{Placements: placements, Implementation: Implementation, Variable: "bootwright_addon_instance", EvidenceVersion: EvidenceVersion, Placement: request.Placement, Tool: evidence.InstalledTool{Kind: request.Tool.Kind, Compatibility: request.Tool.Compatibility, Version: request.Tool.Version, Executable: "oc"}, Deadline: request.Bound().Deadline(), ProducedInput: request.ProducedInputs[0], Removal: removal})
	return result, request, err
}

func (Capability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	request, err := DecodeRequest(definition.Request)
	return request.Bound(), err
}
func (c Capability) ReadsMaterialOnlyInApply(block reconciliation.Block) bool {
	_, err := DecodeRequest(block.Request)
	return err == nil
}

func (c Capability) AdmitAdded(lineage reconciliation.Plan, added reconciliation.Block) error {
	request, err := DecodeRequest(added.Request)
	if err != nil {
		return addonAdditionUndecodable.Fail("the add-on instance "+added.ID+" cannot be added: "+err.Error(), "")
	}
	cluster := request.ProducedInputs[0]
	if !slices.ContainsFunc(lineage.Blocks, func(block reconciliation.Block) bool {
		return block.Kind == cluster.Kind && block.Object == cluster.Object
	}) {
		return addonClusterNotInstalled.Fail("the add-on "+request.Package+" cannot be added: the completed apply did not install the cluster "+request.Cluster, "declare it on a cluster that apply installed, or take the apply back and apply again")
	}
	return nil
}

func (Capability) Addition(block reconciliation.Block) lifecycle.AdditionAnswer {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return lifecycle.AdditionAnswer{Never: true}
	}
	members := [][]string{{"spec", "packages"}, {"spec", "packages", request.Package}}
	return lifecycle.AdditionAnswer{Objects: []lifecycle.AddedObject{{Kind: Kind, Name: request.Binding}, {Kind: Kind, Name: request.Binding, Paths: members}}}
}

func (Capability) Hosts(reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{}, nil
}
