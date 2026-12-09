package lifecycle

import (
	"context"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// capabilityBinding is what the resolved capabilities together need before
// their blocks may run: the host resources they claim and the Secrets their
// execution consumes.
type capabilityBinding struct {
	reservations []infrastructureservices.HostReservation
	hostKeyed    []hostKeyedClaim
	machineKeys  []machineHostPin
	secrets      []string
	external     []string
	// controller is the Machine this Environment selects: on a first apply, the host it runs on.
	controller string
	// warnings are the capabilities' preview rows, shown and never stored.
	warnings []diagnostics.Diagnostic
	pending  []string
	waiting  []string
}

// planFrom asks every resolvable capability for its blocks; planning opens no payload, contacts nothing and materializes no Secret.
func (s engine) planFrom(ctx context.Context, view View, state *compilation.State, scope *reconciliation.PreparationScope, pendable []string) (reconciliation.Plan, capabilityBinding, error) {
	return s.planFromEvidence(ctx, view, state, scope, planningOwners, pendable)
}

func (s engine) planFromEvidence(ctx context.Context, view View, state *compilation.State, scope *reconciliation.PreparationScope, owners ownersOf, pendable []string) (reconciliation.Plan, capabilityBinding, error) {
	evidence := func(ctx context.Context, kind, object string) ([]BlockEvidence, error) {
		return s.objectEvidenceAt(ctx, view, kind, object, owners)
	}
	var retain func([]reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, []string, error)
	if scope != nil {
		retain = func(definitions []reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, []string, error) {
			return s.retainPreparedOwnership(ctx, view, definitions, scope)
		}
	}
	planned, binding, err := s.planWith(ctx, view.Identity(), state, scope, evidence, retain, pendable)
	if err == nil {
		binding, err = s.pendingBinding(view.Identity().Name, state, planned, binding)
	}
	return planned.Plan, binding, err
}

type OfflinePlan struct {
	Plan         reconciliation.Plan
	Definitions  []reconciliation.BlockDefinition
	Reservations []infrastructureservices.HostReservation
	Origins      []EdgeOrigin
	Pending      []reconciliation.BlockDefinition
	Secrets      []string
}

func PlanOffline(ctx context.Context, capabilities CapabilityResolver, options Options, identity ContextIdentity, state *compilation.State, evidence func(context.Context, string, string) ([]BlockEvidence, error)) (OfflinePlan, error) {
	return PlanPendingOffline(ctx, capabilities, options, identity, state, evidence, nil)
}

func PlanPendingOffline(ctx context.Context, capabilities CapabilityResolver, options Options, identity ContextIdentity, state *compilation.State, evidence func(context.Context, string, string) ([]BlockEvidence, error), pendable []string) (OfflinePlan, error) {
	if evidence == nil {
		evidence = func(context.Context, string, string) ([]BlockEvidence, error) { return nil, nil }
	}
	planned, _, err := Service{capabilities: capabilities, options: options}.serving(command{}).planOffline(ctx, identity, state, evidence, pendable)
	return planned, err
}

func PlanPreparationOffline(ctx context.Context, capabilities CapabilityResolver, options Options, identity ContextIdentity, state *compilation.State, evidence func(context.Context, string, string) ([]BlockEvidence, error), scope reconciliation.PreparationScope) (OfflinePlan, error) {
	if evidence == nil {
		evidence = func(context.Context, string, string) ([]BlockEvidence, error) { return nil, nil }
	}
	planner := Service{capabilities: capabilities, options: options}.serving(command{})
	admitted, err := planner.admitPreparation(scope)
	if err != nil {
		return OfflinePlan{}, err
	}
	if err := planner.refuseUnsupported(state, admitted); err != nil {
		return OfflinePlan{}, err
	}
	planned, _, err := planner.planWith(ctx, identity, state, admitted, evidence, nil, nil)
	return planned, err
}

func (s engine) planOffline(ctx context.Context, identity ContextIdentity, state *compilation.State, evidence func(context.Context, string, string) ([]BlockEvidence, error), pendable []string) (OfflinePlan, capabilityBinding, error) {
	if err := s.refuseUnsupported(state, nil); err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	return s.planWith(ctx, identity, state, nil, evidence, nil, pendable)
}

func (s engine) planWith(ctx context.Context, identity ContextIdentity, state *compilation.State, scope *reconciliation.PreparationScope, evidence func(context.Context, string, string) ([]BlockEvidence, error), retain func([]reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, []string, error), pendable []string) (OfflinePlan, capabilityBinding, error) {
	controller, err := controllerMachine(state)
	if err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	bindings := s.planningBindings(scope)
	if len(bindings) == 0 {
		return OfflinePlan{}, capabilityBinding{}, planCapabilityMissing.Fail("no lifecycle capability is available for the selected state", "")
	}
	input := PlanInput{AppliedEvidence: evidence, Verb: reconciliation.Apply, Context: identity, State: state, Controller: controller, Preparation: scope, Derived: NewDerivations(), Pendable: unscoped(scope, pendable)}
	if err := s.validatePreparationScope(ctx, input); err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	var definitions, shapes []reconciliation.BlockDefinition
	var placed []SSHReservation
	var roots map[string]bool
	if scope != nil {
		roots = map[string]bool{}
	}
	binding := capabilityBinding{controller: controller}
	var contributed []contributedClaims
	var claimed claims
	var unplanned []unplannedBinding
	closure := scope != nil && scope.PreparePrerequisites
	members := clusterMachineOwners(state.Effective())
	for _, bound := range bindings {
		capability, ok := s.capabilities.Resolve(bound.Kind, bound.Implementation)
		if !ok {
			return OfflinePlan{}, capabilityBinding{}, planCapabilityMissing.Fail("a declared lifecycle capability does not resolve", "")
		}
		targeted := scope != nil && s.preparesWith(scope, bound)
		planned := input
		if closure && !targeted {
			planned.Preparation = nil
		}
		contribution, err := capability.Plan(ctx, planned)
		if err != nil && closure && !targeted && s.awaitsPreparation(scope, state, err) {
			unplanned = append(unplanned, unplannedBinding{bound: bound, err: err})
			continue
		}
		if err != nil {
			return OfflinePlan{}, capabilityBinding{}, err
		}
		if err := refuseContributionDefects(bound, capability, contribution); err != nil {
			return OfflinePlan{}, capabilityBinding{}, err
		}
		claimed.record(bound, contribution.Definitions)
		if definitions, err = admitDefinitions(definitions, state, bound, contribution.Definitions, scope != nil && (!closure || targeted), members, roots, targeted); err != nil {
			return OfflinePlan{}, capabilityBinding{}, err
		}
		if shapes, err = admitPending(&claimed, shapes, state, bound, contribution.Pending, members); err != nil {
			return OfflinePlan{}, capabilityBinding{}, err
		}
		binding.reservations = append(binding.reservations, contribution.Reservations...)
		contributed = append(contributed, contributedClaims{definitions: contribution.Definitions, reservations: contribution.Reservations, warnings: contribution.Warnings})
		binding.warnings = append(binding.warnings, contribution.Warnings...)
		placed = append(placed, contribution.SSHReservations...)
		for _, reference := range contribution.Secrets {
			if !slices.Contains(binding.secrets, reference) {
				binding.secrets = append(binding.secrets, reference)
			}
		}
	}
	if err := ownFamilyDependencies(bindings, append(slices.Clone(definitions), shapes...)); err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	var owned map[string]bool
	if definitions, owned, err = retainOwned(retain, definitions, roots); err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	if closure {
		retry := s.preparationRetry(identity.Name, contextCommand(identity.Name, string(reconciliation.Apply)))
		if definitions, err = s.preparationClosure(definitions, roots, owned, unplanned, ExternalTargets(state.Effective()), scope, retry); err != nil {
			return OfflinePlan{}, capabilityBinding{}, err
		}
	}
	slices.Sort(binding.secrets)
	if err := claimed.failure(); err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	if err := RefuseTemplateDelimiters(identity.Name, definitions); err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	graph := append(slices.Clone(definitions), shapes...)
	trace := newGraphTrace(graph)
	plan, outside, err := s.freezeRegistered(graph, scope, ExternalTargets(state.Effective()), roots, shapes, trace)
	for _, reference := range outside {
		binding.external = append(binding.external, reference.Kind+"/"+reference.Object)
	}
	if err != nil {
		return OfflinePlan{Plan: plan}, binding, err
	}
	if binding, err = s.bindPlannedClaims(state.Effective(), plan, binding, placed, contributed, roots != nil || len(shapes) != 0, len(shapes) != 0); err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	return OfflinePlan{Plan: plan, Definitions: definitions, Reservations: slices.Clone(binding.reservations), Origins: trace.of(plan), Pending: shapes, Secrets: slices.Clone(binding.secrets)}, binding, nil
}

func (s Service) bindPlannedClaims(catalog api.Catalog, plan reconciliation.Plan, binding capabilityBinding, placed []SSHReservation, contributed []contributedClaims, pruned, pending bool) (capabilityBinding, error) {
	binding.machineKeys = machineHostPins(catalog)
	if pruned {
		touched := touchedMachines(plan)
		placed = slices.DeleteFunc(placed, func(claim SSHReservation) bool { return !touched[claim.Machine] })
		binding.reservations, binding.warnings = keptReservations(plan, contributed)
		if pending {
			binding.reservations = slices.DeleteFunc(binding.reservations, func(claim infrastructureservices.HostReservation) bool {
				machine, claimed := infrastructureservices.ClaimedMachine(claim)
				return claimed && !touched[machine]
			})
		}
		var err error
		if binding, err = s.addedSecrets(plan, binding); err != nil {
			return capabilityBinding{}, err
		}
	}
	if err := refuseOwnSocketConflicts(catalog, binding.controller, binding.reservations, placed); err != nil {
		return capabilityBinding{}, err
	}
	published, keyed, err := publishedSSHClaims(catalog, binding.controller, placed)
	if err != nil {
		return capabilityBinding{}, err
	}
	for _, claim := range keyed {
		claim.reservation += len(binding.reservations)
		binding.hostKeyed = append(binding.hostKeyed, claim)
		if !slices.Contains(binding.secrets, claim.knownHostsRef) {
			binding.secrets = append(binding.secrets, claim.knownHostsRef)
			slices.Sort(binding.secrets)
		}
	}
	binding.reservations = append(binding.reservations, published...)
	if _, err := canonicalReservations(binding.reservations); err != nil {
		return capabilityBinding{}, err
	}
	return binding, nil
}

func admitDefinitions(definitions []reconciliation.BlockDefinition, state *compilation.State, bound CapabilityBinding, contributed []reconciliation.BlockDefinition, gated bool, members map[string][]string, roots map[string]bool, targeted bool) ([]reconciliation.BlockDefinition, error) {
	for _, definition := range contributed {
		consumes, err := derivedConsumes(bound, definition)
		if err != nil {
			return nil, err
		}
		definition.Consumes, definition.Applies = consumes, nil
		if gated && len(definition.Consumes) != 0 {
			return nil, planCapabilityDefect.Fail("a preparation cannot authorize gated destructive effects", "prepare only controller, media and inventory prerequisites")
		}
		if definition.Family != "" && definition.Family != bound.family() {
			return nil, planCapabilityDefect.Fail("the "+bound.Implementation+" capability planned a block of another family", "")
		}
		definition.Family = bound.family()
		definition.ClusterOwners = clusterOwners(state.Effective(), definition)
		if owners := members[definition.Object]; definition.Kind == string(api.Machine) && len(owners) != 0 {
			if len(owners) > 2 {
				return nil, planInputInvalid.Fail("Machine/"+definition.Object+" is a node of more than two clusters: "+strings.Join(owners, ", "), "")
			}
			definition.ClusterOwners = slices.Clone(owners)
		}
		definitions = append(definitions, definition)
		if targeted {
			roots[definition.ID] = true
		}
	}
	return definitions, nil
}

func retainOwned(retain func([]reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, []string, error), definitions []reconciliation.BlockDefinition, roots map[string]bool) ([]reconciliation.BlockDefinition, map[string]bool, error) {
	owned := map[string]bool{}
	if retain == nil {
		return definitions, owned, nil
	}
	definitions, ids, err := retain(definitions)
	if err != nil {
		return nil, nil, err
	}
	for _, id := range ids {
		roots[id], owned[id] = true, true
	}
	return definitions, owned, nil
}

func refuseContributionDefects(bound CapabilityBinding, capability Capability, contribution CapabilityPlan) error {
	if err := refuseUnnamedSecrets(bound.Implementation, capability, contribution); err != nil {
		return err
	}
	declarer, declares := capability.(NeedDeclarer)
	var classes []reconciliation.NeedClass
	if declares {
		classes = declarer.NeedClasses()
	}
	for _, definition := range slices.Concat(contribution.Definitions, contribution.Pending) {
		if err := declaredNeeds(bound, declares, classes, definition); err != nil {
			return err
		}
	}
	return admitBounds(capability, contribution.Definitions)
}

func declaredNeeds(bound CapabilityBinding, declares bool, classes []reconciliation.NeedClass, definition reconciliation.BlockDefinition) error {
	for _, need := range definition.Requires {
		subject := "the " + bound.Implementation + " capability planned block " + definition.ID + " of " + definition.Kind + "/" + definition.Object + " with a need on " + need.Kind + "/" + need.Object
		if need.Family == "" {
			return planCapabilityDefect.Fail(subject+" that names no provision", "")
		}
		if declares && !slices.ContainsFunc(classes, func(class reconciliation.NeedClass) bool { return class.Declares(definition.Kind, need) }) {
			return planCapabilityDefect.Fail(subject+" from "+need.Family+", a need class the capability does not declare", "")
		}
	}
	return nil
}

func ownFamilyDependencies(bindings []CapabilityBinding, definitions []reconciliation.BlockDefinition) error {
	named := map[string]bool{}
	for _, bound := range bindings {
		named[bound.Family] = bound.Family != ""
	}
	families := make(map[string]string, len(definitions))
	for _, definition := range definitions {
		families[definition.ID] = definition.Family
	}
	for _, definition := range definitions {
		for _, id := range definition.Dependencies {
			if family, found := families[id]; found && family != definition.Family && named[family] && named[definition.Family] {
				return planCapabilityDefect.Fail("the "+definition.Implementation+" capability planned block "+definition.ID+" of the "+definition.Family+" family waiting for block "+id+" of the "+family+" family by its identity", "")
			}
		}
	}
	return nil
}

type contributedClaims struct {
	definitions  []reconciliation.BlockDefinition
	reservations []infrastructureservices.HostReservation
	warnings     []diagnostics.Diagnostic
}

func keptReservations(plan reconciliation.Plan, contributed []contributedClaims) ([]infrastructureservices.HostReservation, []diagnostics.Diagnostic) {
	var kept []infrastructureservices.HostReservation
	var warnings []diagnostics.Diagnostic
	for _, contribution := range contributed {
		if len(contribution.definitions) == 0 || slices.ContainsFunc(contribution.definitions, func(d reconciliation.BlockDefinition) bool { _, kept := plan.Block(d.ID); return kept }) {
			kept = append(kept, contribution.reservations...)
			warnings = append(warnings, contribution.warnings...)
		}
	}
	return kept, warnings
}

func touchedMachines(plan reconciliation.Plan) map[string]bool {
	touched := map[string]bool{}
	for _, block := range plan.Blocks {
		if block.Kind == string(api.Machine) {
			touched[block.Object] = true
		}
		for _, group := range block.Groups {
			for _, machine := range group.Machines {
				touched[machine] = true
			}
		}
	}
	return touched
}

func ExternalTargets(catalog api.Catalog) func(reconciliation.ObjectRef) bool {
	return func(target reconciliation.ObjectRef) bool {
		object, found := catalog.Find(api.Kind(target.Kind), target.Object)
		return found && object.Spec().Get("management").Text() == "external"
	}
}

func (s Service) planInput(view View, state *compilation.State, controller string, scope *reconciliation.PreparationScope) PlanInput {
	return s.planInputWithEvidence(view, state, controller, scope, planningOwners)
}

func (s Service) planInputWithEvidence(view View, state *compilation.State, controller string, scope *reconciliation.PreparationScope, owners ownersOf) PlanInput {
	return PlanInput{AppliedEvidence: func(ctx context.Context, kind, object string) ([]BlockEvidence, error) {
		return s.objectEvidenceAt(ctx, view, kind, object, owners)
	}, Verb: reconciliation.Apply, Context: view.Identity(), State: state, Controller: controller, Preparation: scope, Derived: NewDerivations()}
}

// A new plan admits prerequisite evidence only from an active apply lineage.
func planningOwners(ctx context.Context, store recordReader, current lineageMember) ([]lineageMember, error) {
	if trimmed(current.operation) {
		return restoredLineage(ctx, store, current.operation)
	}
	if current.operation.Verb != reconciliation.Apply {
		return nil, nil
	}
	return evidenceOwners(ctx, store, current)
}

// refuseUnsupported refuses every selected object whose realization this
// executable cannot perform, before any registration or effect, with one
// diagnostic per object and reason that names the object, the reason and the
// remedy. A capability reports what it cannot do within its own kinds; the
// engine reports every effect-bearing kind no capability claims at all.
func (s Service) refuseUnsupported(state *compilation.State, scope *reconciliation.PreparationScope) error {
	refused := s.unsupportedRefusals(state, scope)
	if len(refused) == 0 {
		return nil
	}
	return unsupportedFailure(refused)
}

func unsupportedFailure(refused []Refusal) error {
	reported := make([]diagnostics.Diagnostic, 0, len(refused))
	for _, refusal := range refused {
		remediation := refusal.Remediation
		if remediation == "" {
			remediation = "correct " + refusal.identity()
		}
		entry := raised(planObjectUnsupported, refusal.Reason, remediation)
		entry.Field = refusal.Field
		entry.Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: refusal.Kind, Name: refusal.Name}
		reported = append(reported, entry)
	}
	return &diagnostics.Failure{Diagnostics: reported}
}

func (s Service) unsupportedRefusals(state *compilation.State, scope *reconciliation.PreparationScope) []Refusal {
	if scope != nil {
		definition, _ := s.preparationDefinition(scope.Kind)
		refused := Unsupported(preparationResolver{CapabilityResolver: s.capabilities, bindings: s.planningBindings(scope)}, state, definition.Bearing)
		if scope.PreparePrerequisites {
			refused = slices.DeleteFunc(refused, func(refusal Refusal) bool {
				return refusal.Pending != "" && s.awaitsPreparation(scope, state, pendingFailure(refusal))
			})
		}
		return refused
	}
	return Unsupported(s.capabilities, state, s.options.EffectBearing)
}

const supportedExample = "examples/machines/lab-rhel"

// capabilityKinds is the distinct API-kind set this build binds at least one
// implementation for, in binding order.
func (s Service) capabilityKinds() []string {
	var kinds []string
	for _, bound := range s.capabilities.Bindings() {
		if !slices.Contains(kinds, bound.Kind) {
			kinds = append(kinds, bound.Kind)
		}
	}
	return kinds
}

func controllerMachine(state *compilation.State) (string, error) {
	return ControllerMachine(state.Effective())
}

// ControllerMachine names the Machine this context's controller runs on. Every
// placement decision starts from it: the controller is local, and every other
// host is reached through the SSH access its Machine authors.
func ControllerMachine(catalog api.Catalog) (string, error) {
	environments := catalog.OfKind(api.Environment)
	if len(environments) != 1 {
		return "", planEnvironmentInvalid.Fail("the selected state does not contain exactly one Environment", "")
	}
	name := environments[0].Spec().Get("controller", "machineRef").Text()
	if name == "" {
		return "", planEnvironmentInvalid.Fail("the Environment declares no controller Machine", "set spec.controller.machineRef")
	}
	return name, nil
}

func derivedConsumes(bound CapabilityBinding, definition reconciliation.BlockDefinition) ([]string, error) {
	if len(definition.Consumes) != 0 {
		return nil, planCapabilityDefect.Fail("the "+bound.Implementation+" capability set the authorization of the block "+definition.ID+" by hand; the engine derives it from the effects the block's apply declares", "")
	}
	for _, effect := range definition.Applies {
		if !effect.ValidClaim() || effect.Disposition.Kind != reconciliation.DispositionRemoved {
			return nil, planCapabilityDefect.Fail("the "+bound.Implementation+" capability declared for the block "+definition.ID+" an apply effect outside the closed classes and location grammar, or one it does not perform", "")
		}
	}
	return reconciliation.ConsumedBy(definition.Applies), nil
}
