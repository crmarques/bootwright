package providedregistration

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos"
	"github.com/crmarques/bootwright/internal/managedos/providedledger"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

type Capability struct{ runner Runner }

func New(runner Runner) Capability { return Capability{runner: runner} }

type Evidence struct {
	Consumer      string                    `json:"consumer"`
	Postcondition bool                      `json:"postcondition"`
	Recorded      *bool                     `json:"recorded,omitempty"`
	Request       string                    `json:"request"`
	Settings      []providedledger.Reported `json:"settings,omitempty"`
	State         string                    `json:"state"`
	Version       string                    `json:"version"`
}

var settings = []providedledger.Setting{
	{Key: "repo-ca-file", Class: providedledger.ClassFile, Shown: "the Satellite CA /etc/rhsm/ca/bootwright-satellite.pem"},
	{Key: "rhsm.baseurl", Class: providedledger.ClassSetting, Shown: "rhsm.baseurl in /etc/rhsm/rhsm.conf"},
	{Key: "rhsm.repo_ca_cert", Class: providedledger.ClassSetting, Shown: "rhsm.repo_ca_cert in /etc/rhsm/rhsm.conf"},
	{Key: "server.hostname", Class: providedledger.ClassSetting, Shown: "server.hostname in /etc/rhsm/rhsm.conf"},
	{Key: "server.insecure", Class: providedledger.ClassSetting, Shown: "server.insecure in /etc/rhsm/rhsm.conf"},
	{Key: "server.port", Class: providedledger.ClassSetting, Shown: "server.port in /etc/rhsm/rhsm.conf"},
	{Key: "server.prefix", Class: providedledger.ClassSetting, Shown: "server.prefix in /etc/rhsm/rhsm.conf"},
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
		return plan, requestInvalid.Fail("provided registration planning requires compiled state", "")
	}
	catalog := input.State.Effective()
	for _, object := range catalog.OfKind(api.Machine) {
		reference := machine.ProvidedSubscription(object)
		if reference == "" {
			continue
		}
		placement, err := machine.PlacementFor(object, input.Controller)
		if err != nil {
			return plan, err
		}
		entitlement, found := catalog.Find(api.Entitlement, reference)
		if !found {
			return plan, requestInvalid.Fail("Entitlement/"+reference+" of Machine/"+object.Name()+" is not in the selected state", "")
		}
		satellite := entitlement.Spec().Get("rhsm", "satellite")
		id := Identity{Block: blockID(object.Name()), Context: input.Context.Name, Object: object.Name()}
		request := Request{EntitlementRef: reference, Identity: id, Placement: placement, Version: Version,
			Satellite: Satellite{ContentBaseURL: satellite.Get("contentBaseURL").Text(), Hostname: satellite.Get("hostname").Text(), TrustBundleRef: satellite.Get("trustBundleRef").Text()}}
		data, err := reconciliation.Freeze(request, "provided registration")
		if err != nil {
			return plan, err
		}
		if _, err := decodeRequest(data); err != nil {
			return plan, err
		}
		description := "converge the Satellite registration of " + id.Object + " onto " + request.Satellite.Hostname
		impacts := []string{"point the subscription configuration of " + id.Object + " at " + request.Satellite.Hostname + " and regenerate its repositories"}
		if input.Verb == reconciliation.Destroy {
			description, impacts = retentionDescription(id.Object), nil
		}
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{
			ID: id.Block, Description: description, Stage: reconciliation.StageMachines,
			Kind: string(api.Machine), Object: id.Object, Family: machine.ProvidedRegistrationFamily,
			Implementation: Implementation, ContentDigest: ContentDigest(), Request: data,
			Requires: []reconciliation.ObjectRef{{Kind: string(api.Machine), Object: id.Object, Family: machine.HardwareFamily}},
			Impacts:  impacts,
		})
		plan.Secrets = append(plan.Secrets, placement.SecretReferences()...)
		plan.Secrets = append(plan.Secrets, request.Satellite.TrustBundleRef)
	}
	plan.Secrets = lifecycle.SecretNames(plan.Secrets...)
	return plan, nil
}

func (Capability) PrecedesController(reconciliation.BlockDefinition) bool { return true }

func (Capability) Claimed(catalog api.Catalog) []string {
	var objects []string
	for _, object := range catalog.OfKind(api.Machine) {
		if machine.ProvidedSubscription(object) != "" {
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
	if err != nil {
		return nil, err
	}
	return append(request.Placement.SecretReferences(), request.Satellite.TrustBundleRef), nil
}

func (Capability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := decodeBlock(block)
	if err != nil {
		return nil, err
	}
	return request.Placement.SecretClasses().Add(secrets.TrustAnchor, request.Satellite.TrustBundleRef), nil
}

func (c Capability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	result, state, err := c.run(ctx, execution, "apply", "", 10*time.Minute)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	if state != reconciliation.EffectCompleted || !result.Outcome.Settled() {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, registrationUnproved.Fail("Machine/"+execution.Block.Object+" did not prove its registration", "")
	}
	return lifecycle.Result{Outcome: result.Outcome, Evidence: result.Evidence}, nil
}

func (c Capability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	result, state, err := c.run(ctx, execution, "observe", "", 2*time.Minute)
	return lifecycle.Observation{Effect: state, Outcome: reconciliation.OutcomeUnchanged, Evidence: result.Evidence}, err
}

func (c Capability) run(ctx context.Context, execution lifecycle.Execution, operation, ledger string, deadline time.Duration) (lifecycle.RunResult, reconciliation.EffectState, error) {
	unknown := reconciliation.EffectUnknown
	request, err := decodeBlock(execution.Block)
	if err != nil {
		return lifecycle.RunResult{}, unknown, err
	}
	if c.runner == nil || execution.ApplyOperation == "" {
		return lifecycle.RunResult{}, unknown, requestInvalid.Fail("provided registration requires its adapter and original apply identity", "")
	}
	values, err := providedledger.Values(execution, request.Identity.Object, ledger, nil)
	if err != nil {
		return lifecycle.RunResult{}, unknown, requestInvalid.Fail("provided registration of Machine/"+request.Identity.Object+": "+err.Error(), "")
	}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{
		Implementation: Implementation, Operation: operation, Variable: "bootwright_provided_registration",
		Canonical: execution.Block.Request, Placement: request.Placement, Deadline: deadline,
		Materials: []lifecycle.MaterialFile{{Name: "satellite-ca", Secret: request.Satellite.TrustBundleRef, Part: secrets.CertificatePart, Variable: "satelliteCA"}},
		Values:    values, Refusals: refusals(request),
	}))
	if err != nil {
		return result, unknown, err
	}
	evidence, err := reconciliation.DecodeEvidence[Evidence](result.Evidence, providedledger.MaxEvidence, "provided registration")
	if err != nil || evidence.Version != EvidenceVersion || evidence.Request != execution.Block.RequestDigest {
		return result, unknown, nil
	}
	recorded := providedledger.Recorded[Evidence](execution.PreviousEvidence)
	if effect, removal := providedledger.Released(ledger, evidence.State, recorded); removal {
		if !providedledger.ValidReported(evidence.Settings, settings) || evidence.Consumer != "" || !providedledger.Settled(ledger, evidence.State, evidence.Postcondition) {
			return result, unknown, nil
		}
		if providedledger.Missing(ledger, evidence.State, recorded) {
			return result, unknown, providedledger.MissingRecord("registration", request.Identity.Object, execution, registrationRefused.Fail)
		}
		if ledger == providedledger.ReleaseOperation && effect == reconciliation.EffectCompleted {
			providedledger.Report(ctx, execution, request.Identity.Object, evidence.Settings)
		}
		return result, effect, nil
	}
	if evidence.Settings != nil {
		return result, unknown, nil
	}
	switch evidence.State {
	case "absent":
		if evidence.Consumer == "" && !evidence.Postcondition {
			return result, reconciliation.EffectNoEffect, nil
		}
	case "diverged":
		if evidence.Consumer != "" && !evidence.Postcondition {
			return result, reconciliation.EffectPartial, nil
		}
	case "converged", "unchanged":
		if evidence.Consumer != "" {
			if evidence.Postcondition {
				return result, reconciliation.EffectCompleted, nil
			}
			return result, reconciliation.EffectPartial, nil
		}
	}
	return result, unknown, nil
}

func refusals(request Request) map[string]error {
	name, hostname, bundle := "Machine/"+request.Identity.Object, request.Satellite.Hostname, "Secret/"+request.Satellite.TrustBundleRef
	refuse := func(message, remedy string) error { return registrationRefused.Fail(message, remedy) }
	ledger := providedledger.Refusals("registration", request.Identity.Object, registrationRefused.Fail)
	maps.Copy(ledger, map[string]error{
		"registration-absent": refuse(name+" holds no consumer certificate, and the registration of a provided Machine is its owner's",
			"register "+name+" with the Satellite "+hostname+", under any of its names, and repeat apply"),
		"registration-foreign": refuse("the Satellite "+hostname+" does not know the consumer that "+name+" is registered as",
			"register "+name+" with the Satellite "+hostname+", or name the Entitlement of the Satellite it is registered with in spec.os.provided.subscription.entitlementRef on "+name+", and repeat apply"),
		"registration-trust": refuse(name+" reached the Satellite "+hostname+", which presented a certificate that the CA bundle of "+bundle+" does not verify",
			"set "+bundle+" to the CA that signs the certificate of "+hostname+", such as the Satellite's katello-server-ca.crt, and repeat apply"),
		"registration-trust-path": lifecycle.DetailRefusal{Render: func(detail string) error {
			return refuse("the CA trust path of "+name+" is not safe: "+managedos.TrustPathFinding(detail), managedos.TrustPathRemedy+", and repeat apply")
		}},
		"registration-unavailable": refuse(name+" could not prove its consumer to the Satellite "+hostname+" or run its subscription tooling",
			"restore the route from "+name+" to the Satellite "+hostname+" and its subscription tooling, whose record under "+providedledger.Directory+" keeps the settings a failed apply restores, and repeat apply"),
		"registration-content-root": refuse("the repositories of "+name+" are not all served beneath the content root "+request.Satellite.ContentBaseURL,
			"make the Satellite "+hostname+" serve the host's repositories beneath "+request.Satellite.ContentBaseURL+", or correct spec.rhsm.satellite.contentBaseURL on Entitlement/"+request.EntitlementRef+", and repeat apply"),
	})
	return ledger
}

func validRelease(evidence Evidence) bool {
	return (evidence.State == "released" || evidence.State == "absent") && evidence.Consumer == "" && evidence.Postcondition && providedledger.ValidReported(evidence.Settings, settings)
}

func (Capability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	request, err := decodeBlock(block)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return lifecycle.Removal{Reads: true, Description: retentionDescription(request.Identity.Object), Effects: effects(request.Identity.Object)}, nil
}

func (Capability) Adopts(block reconciliation.Block) []string {
	return []string{block.Object}
}

func (Capability) Loci(block reconciliation.Block) []lifecycle.Locus {
	return []lifecycle.Locus{{Machine: block.Object, Methods: []string{lifecycle.Abandon}}}
}

func (c Capability) Relax(ctx context.Context, block reconciliation.Block, method, machine string) (lifecycle.Removal, error) {
	if !lifecycle.OffersRelaxation(c, block, machine, method) {
		return lifecycle.Removal{}, requestInvalid.Fail("the Satellite registration of Machine/"+block.Object+" offers no "+method+" relaxation for Machine/"+machine, "")
	}
	removal, err := c.Removal(ctx, block)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	impacts := []string{"leave the provided-host registration record on " + machine + " unreleased; a later apply needs --authorize rollback=" + machine}
	return lifecycle.Removal{Description: "leave the Satellite registration of " + machine + " and its record in place, contacting nothing", Impacts: impacts, Effects: removal.Effects, Reads: true}, nil
}

func (Capability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.KeptAs(reconciliation.OnKeptUntouched)}.Of(lifecycle.Prepares, block.Object), nil
}

func retentionDescription(machine string) string {
	return "retain the Satellite registration of " + machine + " and release its provided-host record"
}

func (Capability) Quiescent(ctx context.Context, _ lifecycle.Probe) (lifecycle.Quiescence, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Quiescence{State: lifecycle.Unproved}, err
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "removal retains the Machine, its registration and its configuration"}, nil
}

func (c Capability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	result, state, err := c.run(ctx, execution, "destroy", providedledger.ReleaseOperation, 3*time.Minute)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	if state != reconciliation.EffectCompleted {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, registrationUnproved.Fail("Machine/"+execution.Block.Object+" did not prove its provided-host record released", "")
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: result.Evidence}, nil
}

func (c Capability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	result, state, err := c.run(ctx, execution, "observe", providedledger.InspectOperation, 2*time.Minute)
	return lifecycle.Observation{Effect: state, Outcome: reconciliation.OutcomeChanged, Evidence: result.Evidence}, err
}

func (Capability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	request, err := decodeBlock(block)
	if verb != reconciliation.Apply || err != nil || len(data) == 0 {
		return lifecycle.Unresolved{}, false
	}
	subject := "the Satellite registration of Machine " + block.Object
	if _, err := reconciliation.DecodeEvidence[Evidence](data, 4096, "provided registration"); err != nil {
		cause := lifecycle.Undecodable(subject, err)
		cause.Host = lifecycle.PlacedOn(request.Placement)
		return cause.Unresolved(), true
	}
	return lifecycle.Drifted(verb, subject, lifecycle.PlacedOn(request.Placement),
		registrationUnproved.Fail("Machine/"+block.Object+" did not prove its Satellite registration", "check the host's subscription configuration before repeating the operation"))
}

func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	if _, err := decodeBlock(block); err != nil {
		return err
	}
	mismatch := registrationUnproved.Fail("Machine/"+block.Object+" holds registration evidence that does not match its request", "")
	if verb != reconciliation.Apply {
		if len(data) == 0 {
			return nil
		}
		evidence, err := reconciliation.DecodeEvidence[Evidence](data, providedledger.MaxEvidence, "provided registration")
		if err != nil || evidence.Version != EvidenceVersion || evidence.Request != block.RequestDigest || !validRelease(evidence) {
			return mismatch
		}
		return nil
	}
	evidence, err := reconciliation.DecodeEvidence[Evidence](data, 4096, "provided registration")
	if err != nil || evidence.Version != EvidenceVersion || evidence.Request != block.RequestDigest ||
		!slices.Contains([]string{"converged", "unchanged"}, evidence.State) || evidence.Consumer == "" || !evidence.Postcondition {
		return mismatch
	}
	return nil
}

func (Capability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{{Machine: block.Object, Use: capability.Placed}}, nil
}

func effects(machine string) []reconciliation.LocatedEffect {
	effects := append(providedledger.Effects(machine, settings), reconciliation.LocatedEffect{
		Class: reconciliation.EffectCredential, Location: reconciliation.RootOf(machine), Object: "the Satellite registration and its repository files",
		Disposition: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOperatorHost},
	})
	slices.SortFunc(effects, reconciliation.CompareEffects)
	return effects
}

func (Capability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}

func (Capability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.Machine)
}

func (e Evidence) RecordedFlag() *bool {
	return e.Recorded
}
