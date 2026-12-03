package lifecycle

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

// capabilityBinding is what the resolved capabilities together need before
// their blocks may run: the host resources they claim and the Secrets their
// execution consumes.
type capabilityBinding struct {
	reservations []infrastructureservices.HostReservation
	hostKeyed    []hostKeyedClaim
	secrets      []string
	external     []string
	// controller is the Machine this Environment selects: on a first apply, the host it runs on.
	controller string
	// warnings are the capabilities' preview rows, shown and never stored.
	warnings []diagnostics.Diagnostic
}

// compile reads the frozen input once, so no decision compiles one revision twice.
func (s Service) compile(ctx context.Context, view View) (*compilation.State, error) {
	return s.compileSources(ctx, view.Inputs())
}

type compilations struct {
	compiler Compiler
	mutex    sync.Mutex
	states   map[string]*compilation.State
}

func newCompilations(compiler Compiler) *compilations {
	return &compilations{compiler: compiler, states: map[string]*compilation.State{}}
}

func (c *compilations) compile(ctx context.Context, view View) (*compilation.State, error) {
	return c.compileSources(ctx, view.Inputs())
}

func compiledKey(sources desiredstate.Sources) string {
	order := make([]string, 0, len(sources.Files)+len(sources.Markers))
	for _, file := range slices.Concat(sources.Files, sources.Markers) {
		order = append(order, file.Path())
	}
	key, _ := json.Marshal([]any{digestOf(sources), len(sources.Files), order, sources.Roots, sources.SkippedSecrets})
	return string(key)
}

func (s Service) compileSources(ctx context.Context, sources desiredstate.Sources) (*compilation.State, error) {
	return compileWith(ctx, s.compiler, sources)
}

func (c *compilations) compileSources(ctx context.Context, sources desiredstate.Sources) (*compilation.State, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := compiledKey(sources)
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if state, found := c.states[key]; found {
		return state, nil
	}
	state, err := compileWith(ctx, c.compiler, sources)
	if err != nil {
		return nil, err
	}
	c.states[key] = state
	return state, nil
}

func compileWith(ctx context.Context, compiler Compiler, sources desiredstate.Sources) (*compilation.State, error) {
	state, report, err := compiler.Compile(ctx, sources)
	if err != nil {
		return nil, err
	}
	if state == nil || report == nil {
		return nil, planInputUncompilable.Fail("the frozen desired state could not be compiled", "repair the input with validate and import it again")
	}
	return state, nil
}

// dependOnController makes every block outside each controller block's own
// requirements wait for it once requirements resolve, the controller blocks
// taken so each follows those it waits for; any other block a later one waits
// for must already wait for an earlier one and be one its capability runs
// without those clients. It is the one dependency the engine owns.
func (s Service) dependOnController(definitions []reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, error) {
	return DependOnController(s.capabilities, definitions)
}

func DependOnController(capabilities CapabilityResolver, definitions []reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, error) {
	stages := controllerOrder(definitions)
	for position, identity := range stages {
		ancestors := ancestorsOf(definitions, identity)
		for _, definition := range definitions {
			if !ancestors[definition.ID] || definition.Stage == reconciliation.StageController {
				continue
			}
			capability, ok := capabilities.Resolve(definition.Kind, definition.Implementation)
			precursor, precedes := capability.(ControllerPrecursor)
			if !ok || !precedes || !precursor.PrecedesController(definition) || position > 0 && !waitsForAny(definitions, definition.ID, stages[:position]) {
				return nil, planControllerOrder.Fail("block "+identity+" waits for block "+definition.ID+", which runs only after the controller stage it waits for",
					"place "+definition.Kind+"/"+definition.Object+" where the controller stage need not wait for it")
			}
		}
		for index, definition := range definitions {
			if definition.ID == identity || ancestors[definition.ID] || slices.Contains(definition.Dependencies, identity) {
				continue
			}
			capability, _ := capabilities.Resolve(definition.Kind, definition.Implementation)
			if independent, ok := capability.(ControllerIndependent); ok && independent.IndependentOfController(definition) {
				continue
			}
			dependencies := append(slices.Clone(definition.Dependencies), identity)
			slices.Sort(dependencies)
			definitions[index].Dependencies = dependencies
		}
	}
	return definitions, nil
}

func controllerOrder(definitions []reconciliation.BlockDefinition) []string {
	var pending, ordered []string
	for _, definition := range definitions {
		if definition.Stage == reconciliation.StageController {
			pending = append(pending, definition.ID)
		}
	}
	slices.Sort(pending)
	for len(pending) != 0 {
		next := slices.IndexFunc(pending, func(identity string) bool {
			ancestors := ancestorsOf(definitions, identity)
			return !slices.ContainsFunc(pending, func(other string) bool { return ancestors[other] })
		})
		if next < 0 {
			next = 0
		}
		ordered, pending = append(ordered, pending[next]), slices.Delete(pending, next, next+1)
	}
	return ordered
}

func waitsForAny(definitions []reconciliation.BlockDefinition, identity string, stages []string) bool {
	ancestors := ancestorsOf(definitions, identity)
	return slices.ContainsFunc(stages, func(stage string) bool { return ancestors[stage] })
}

func ancestorsOf(definitions []reconciliation.BlockDefinition, identity string) map[string]bool {
	waits := map[string][]string{}
	for _, definition := range definitions {
		waits[definition.ID] = definition.Dependencies
	}
	ancestors := map[string]bool{}
	pending := slices.Clone(waits[identity])
	for len(pending) != 0 {
		next := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if ancestors[next] || next == identity {
			continue
		}
		ancestors[next] = true
		pending = append(pending, waits[next]...)
	}
	return ancestors
}

// planFrom asks every resolvable capability for its blocks; planning opens no payload, contacts nothing and materializes no Secret.
func (s Service) planFrom(ctx context.Context, view View, state *compilation.State, scope *reconciliation.PreparationScope) (reconciliation.Plan, capabilityBinding, error) {
	return s.planFromEvidence(ctx, view, state, scope, planningOwners)
}

func (s Service) planFromEvidence(ctx context.Context, view View, state *compilation.State, scope *reconciliation.PreparationScope, owners ownersOf) (reconciliation.Plan, capabilityBinding, error) {
	evidence := func(ctx context.Context, kind, object string) ([]BlockEvidence, error) {
		return s.objectEvidenceAt(ctx, view, kind, object, owners)
	}
	var retain func([]reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, []string, error)
	if scope != nil {
		retain = func(definitions []reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, []string, error) {
			return s.retainPreparedOwnership(ctx, view, definitions, scope)
		}
	}
	planned, binding, err := s.planWith(ctx, view.Identity(), state, scope, evidence, retain)
	return planned.Plan, binding, err
}

type OfflinePlan struct {
	Plan         reconciliation.Plan
	Definitions  []reconciliation.BlockDefinition
	Reservations []infrastructureservices.HostReservation
	Origins      []EdgeOrigin
}

func PlanOffline(ctx context.Context, capabilities CapabilityResolver, options Options, identity ContextIdentity, state *compilation.State, evidence func(context.Context, string, string) ([]BlockEvidence, error)) (OfflinePlan, error) {
	if evidence == nil {
		evidence = func(context.Context, string, string) ([]BlockEvidence, error) { return nil, nil }
	}
	planned, _, err := Service{capabilities: capabilities, options: options}.planOffline(ctx, identity, state, evidence)
	return planned, err
}

func PlanPreparationOffline(ctx context.Context, capabilities CapabilityResolver, options Options, identity ContextIdentity, state *compilation.State, evidence func(context.Context, string, string) ([]BlockEvidence, error), scope reconciliation.PreparationScope) (OfflinePlan, error) {
	if evidence == nil {
		evidence = func(context.Context, string, string) ([]BlockEvidence, error) { return nil, nil }
	}
	planner := Service{capabilities: capabilities, options: options}
	admitted, err := planner.admitPreparation(scope)
	if err != nil {
		return OfflinePlan{}, err
	}
	if err := planner.refuseUnsupported(state, admitted); err != nil {
		return OfflinePlan{}, err
	}
	planned, _, err := planner.planWith(ctx, identity, state, admitted, evidence, nil)
	return planned, err
}

func (s Service) planOffline(ctx context.Context, identity ContextIdentity, state *compilation.State, evidence func(context.Context, string, string) ([]BlockEvidence, error)) (OfflinePlan, capabilityBinding, error) {
	if err := s.refuseUnsupported(state, nil); err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	return s.planWith(ctx, identity, state, nil, evidence, nil)
}

func (s Service) planWith(ctx context.Context, identity ContextIdentity, state *compilation.State, scope *reconciliation.PreparationScope, evidence func(context.Context, string, string) ([]BlockEvidence, error), retain func([]reconciliation.BlockDefinition) ([]reconciliation.BlockDefinition, []string, error)) (OfflinePlan, capabilityBinding, error) {
	controller, err := controllerMachine(state)
	if err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	bindings := s.planningBindings(scope)
	if len(bindings) == 0 {
		return OfflinePlan{}, capabilityBinding{}, planCapabilityMissing.Fail("no lifecycle capability is available for the selected state", "")
	}
	input := PlanInput{AppliedEvidence: evidence, Verb: reconciliation.Apply, Context: identity, State: state, Controller: controller, Preparation: scope, Derived: NewDerivations()}
	if err := s.validatePreparationScope(ctx, input); err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	var definitions []reconciliation.BlockDefinition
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
		if err := refuseUnnamedSecrets(bound.Implementation, capability, contribution); err != nil {
			return OfflinePlan{}, capabilityBinding{}, err
		}
		claimed.record(bound, contribution.Definitions)
		if definitions, err = admitDefinitions(definitions, state, bound, contribution.Definitions, scope != nil && (!closure || targeted), members, roots, targeted); err != nil {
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
	owned := map[string]bool{}
	if retain != nil {
		var ids []string
		if definitions, ids, err = retain(definitions); err != nil {
			return OfflinePlan{}, capabilityBinding{}, err
		}
		for _, id := range ids {
			roots[id], owned[id] = true, true
		}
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
	trace := newGraphTrace(definitions)
	plan, outside, err := s.freezeTracedGraph(slices.Clone(definitions), scope, ExternalTargets(state.Effective()), roots, trace)
	for _, reference := range outside {
		binding.external = append(binding.external, reference.Kind+"/"+reference.Object)
	}
	if err != nil {
		return OfflinePlan{Plan: plan}, binding, err
	}
	if binding, err = s.bindPlannedClaims(state.Effective(), plan, binding, placed, contributed, roots != nil); err != nil {
		return OfflinePlan{}, capabilityBinding{}, err
	}
	return OfflinePlan{Plan: plan, Definitions: definitions, Reservations: slices.Clone(binding.reservations), Origins: trace.of(plan)}, binding, nil
}

func (s Service) bindPlannedClaims(catalog api.Catalog, plan reconciliation.Plan, binding capabilityBinding, placed []SSHReservation, contributed []contributedClaims, pruned bool) (capabilityBinding, error) {
	if pruned {
		touched := touchedMachines(plan)
		placed = slices.DeleteFunc(placed, func(claim SSHReservation) bool { return !touched[claim.Machine] })
		binding.reservations, binding.warnings = keptReservations(plan, contributed)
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

func admitDefinitions(definitions []reconciliation.BlockDefinition, state *compilation.State, bound CapabilityBinding, contributed []reconciliation.BlockDefinition, gated bool, members map[string]string, roots map[string]bool, targeted bool) ([]reconciliation.BlockDefinition, error) {
	for _, definition := range contributed {
		if gated && len(definition.Consumes) != 0 {
			return nil, planCapabilityDefect.Fail("a preparation cannot authorize gated destructive effects", "prepare only controller, media and inventory prerequisites")
		}
		if definition.Family != "" && definition.Family != bound.family() {
			return nil, planCapabilityDefect.Fail("the "+bound.Implementation+" capability planned a block of another family", "")
		}
		definition.Family = bound.family()
		definition.ClusterOwners = clusterOwners(state.Effective(), definition)
		if owner := members[definition.Object]; definition.Kind == string(api.Machine) && owner != "" {
			definition.ClusterOwners = []string{owner}
		}
		definitions = append(definitions, definition)
		if targeted {
			roots[definition.ID] = true
		}
	}
	return definitions, nil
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

func (s Service) freezeApplyGraph(definitions []reconciliation.BlockDefinition, scope *reconciliation.PreparationScope, external func(reconciliation.ObjectRef) bool, roots map[string]bool) (reconciliation.Plan, []reconciliation.ObjectRef, error) {
	return s.freezeTracedGraph(definitions, scope, external, roots, nil)
}

func (s Service) freezeTracedGraph(definitions []reconciliation.BlockDefinition, scope *reconciliation.PreparationScope, external func(reconciliation.ObjectRef) bool, roots map[string]bool, trace *graphTrace) (reconciliation.Plan, []reconciliation.ObjectRef, error) {
	definitions = dependOnEnrollment(definitions)
	trace.passed(OriginEnrollment, definitions)
	definitions = dependOnProvidedUpdates(definitions)
	trace.passed(OriginProvidedWait, definitions)
	definitions, err := s.dependOnStageTails(definitions)
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	trace.passed(OriginStageTail, definitions)
	definitions, err = s.dependOnProducedInputs(definitions)
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	trace.passed(OriginProducedInput, definitions)
	trace.resolved(definitions)
	definitions, outside, err := reconciliation.ResolveRequirementsBeside(definitions, external)
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	if definitions, err = s.dependOnController(definitions); err != nil {
		return reconciliation.Plan{}, nil, err
	}
	trace.passed(OriginController, definitions)
	if roots != nil {
		definitions = preparedClosure(definitions, roots)
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	plan, err = s.freezeExecutionPlan(plan, scope)
	return plan, outside, err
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

// refuseOwnSocketConflicts compares the sockets this context's own blocks claim
// on one host as another context's are compared on the controller, so two of
// them that could never both listen refuse before the plan exists. A claim is
// qualified by the host its block is placed on: the controller, or the host its
// SSH placement reaches, named by address and port rather than by Machine, so
// two Machines reaching one host share it and one reaching the controller
// shares the controller's. The controller is compared first, then each SSH
// host in the name order of the first Machine reaching it.
func refuseOwnSocketConflicts(catalog api.Catalog, controller string, reservations []infrastructureservices.HostReservation, placed []SSHReservation) error {
	own, _ := catalog.Find(api.Machine, controller)
	local := &hostClaims{claims: slices.Clone(reservations), through: make([]string, len(reservations))}
	remote := map[string]*hostClaims{}
	for _, claim := range placed {
		host := local
		if !machine.ReachesController(own, claim.Address, claim.Port) {
			endpoint := machine.SSHHost(claim.Address, claim.Port)
			if host = remote[endpoint]; host == nil {
				host = &hostClaims{endpoint: endpoint}
				remote[endpoint] = host
			}
		}
		host.claims = append(host.claims, claim.Reservation)
		host.through = append(host.through, claim.Machine)
	}
	ordered := slices.SortedFunc(maps.Values(remote), func(first, second *hostClaims) int {
		return strings.Compare(slices.Min(first.through), slices.Min(second.through))
	})
	for _, host := range append([]*hostClaims{local}, ordered...) {
		if conflict, found := infrastructureservices.ConflictingSockets(host.claims); found {
			return socketConflict(conflict, host.name(conflict))
		}
	}
	return nil
}

type hostKeyedClaim struct {
	reservation   int
	keys          []string
	machine       string
	address       string
	port          int
	knownHostsRef string
	controller    string
	declared      []string
}

// publishedSSHClaims qualifies each SSH-placed claim's keys by its host unless that host is the controller (Q96).
func publishedSSHClaims(catalog api.Catalog, controller string, placed []SSHReservation) ([]infrastructureservices.HostReservation, []hostKeyedClaim, error) {
	own, _ := catalog.Find(api.Machine, controller)
	published := make([]infrastructureservices.HostReservation, 0, len(placed))
	var keyed []hostKeyedClaim
	for _, claim := range placed {
		reservation := claim.Reservation
		reservation.Keys = slices.Clone(reservation.Keys)
		if machine.ReachesController(own, claim.Address, claim.Port) {
			published = append(published, reservation)
			continue
		}
		claimed := slices.Clone(reservation.Keys)
		reservation.Keys = infrastructureservices.QualifiedKeys(infrastructureservices.SSHReservationQualifier(claim.Address, claim.Port), reservation.Keys)
		if slices.ContainsFunc(reservation.Keys, func(key string) bool { return len(key) > infrastructureservices.MaxReservationKeyBytes }) {
			return nil, nil, planReservationKeyTooLong.Fail(
				"the SSH address "+claim.Address+" of Machine/"+claim.Machine+" is too long to qualify the host reservations "+
					reservation.Kind+" "+reservation.Service+" publishes, which hold at most "+strconv.Itoa(infrastructureservices.MaxReservationKeyBytes)+" bytes each",
				"reach Machine/"+claim.Machine+" by a shorter address")
		}
		if slices.ContainsFunc(claimed, func(key string) bool {
			return len(key)+infrastructureservices.SSHHostKeyQualifierBytes > infrastructureservices.MaxReservationKeyBytes
		}) {
			return nil, nil, planReservationKeyTooLong.Fail(
				"a host reservation key of "+reservation.Kind+" "+reservation.Service+", placed on Machine/"+claim.Machine+
					", is too long to be keyed by that host's SSH host key as well, within the "+strconv.Itoa(infrastructureservices.MaxReservationKeyBytes)+" bytes each key holds",
				"place "+reservation.Kind+" "+reservation.Service+" on the controller Machine, or give it a shorter name")
		}
		if claim.Installed {
			published = append(published, reservation)
			continue
		}
		if claim.KnownHostsRef == "" {
			return nil, nil, planHostKeyUnbound.Fail("lifecycle placement requires a bound SSH host key",
				"author access.ssh.knownHostsRef on Machine/"+claim.Machine)
		}
		keyed = append(keyed, hostKeyedClaim{reservation: len(published), keys: claimed,
			machine: claim.Machine, address: claim.Address, port: claim.Port, knownHostsRef: claim.KnownHostsRef,
			controller: controller, declared: machine.DeclaredAddresses(own)})
		published = append(published, reservation)
	}
	return published, keyed, nil
}

func hostKeyedReservations(binding capabilityBinding, material func(hostKeyedClaim) map[string]secrets.Material, controllerKeys []infrastructureservices.Qualifier) ([]infrastructureservices.HostReservation, error) {
	reservations := slices.Clone(binding.reservations)
	for _, claim := range binding.hostKeyed {
		qualifier, err := pinnedHostQualifier(claim, material(claim))
		if err != nil {
			reservation := reservations[claim.reservation]
			return nil, planHostKeyUnreadable.Fail(
				"the SSH host key Secret "+claim.knownHostsRef+" of Machine/"+claim.machine+" binds no readable host key ("+firstMessage(err)+
					"), so the host reservations "+reservation.Kind+" "+reservation.Service+" publishes there cannot name the host it pins",
				"author access.ssh.knownHostsRef on Machine/"+claim.machine+" as one known-hosts entry for "+machine.SSHHost(claim.address, claim.port))
		}
		if slices.Contains(controllerKeys, qualifier) {
			return nil, undeclaredControllerAddress(claim)
		}
		reservation := reservations[claim.reservation]
		reservation.Keys = append(slices.Clone(reservation.Keys), infrastructureservices.QualifiedKeys(qualifier, claim.keys)...)
		reservations[claim.reservation] = reservation
	}
	return canonicalReservations(reservations)
}

func undeclaredControllerAddress(claim hostKeyedClaim) error {
	declared := "it declares no address"
	if len(claim.declared) != 0 {
		declared = "it declares " + strings.Join(claim.declared, ", ")
	}
	remediation := "reach Machine/" + claim.controller + " at port 22 on an address it declares, "
	if claim.port == 22 {
		remediation += "declare " + claim.address + " on Machine/" + claim.controller + ", "
	}
	return planHostKeyUnbound.Fail(
		"Machine/"+claim.machine+" reaches the controller, whose SSH host key its access.ssh.knownHostsRef pins, at "+machine.SSHHost(claim.address, claim.port)+
			", which is not port 22 at an address the controller Machine/"+claim.controller+" declares ("+declared+
			"), so its claims would not meet the controller's own",
		remediation+"place the work on Machine/"+claim.controller+", or give Machine/"+claim.machine+" its own SSH host keys")
}

func controllerKeyQualifiers(ctx context.Context, keys ControllerHostKeys) ([]infrastructureservices.Qualifier, error) {
	if keys == nil {
		return nil, nil
	}
	found, err := keys.SSHHostKeys(ctx)
	if err != nil {
		return nil, err
	}
	var qualifiers []infrastructureservices.Qualifier
	for _, key := range found {
		if qualifier, ok := infrastructureservices.HostKeyQualifier(key.Fingerprint()); ok {
			qualifiers = append(qualifiers, qualifier)
		}
	}
	return qualifiers, nil
}

// hostKeysOf reads a claim its own steps make from its own binding, a kept claim from its Machine's.
func hostKeysOf(plan, own reconciliation.Plan, material stepMaterial) func(hostKeyedClaim) map[string]secrets.Material {
	return func(claim hostKeyedClaim) map[string]secrets.Material {
		if slices.ContainsFunc(own.Blocks, func(block reconciliation.Block) bool {
			return block.Kind == string(api.Machine) && block.Object == claim.machine
		}) {
			return material.of("")
		}
		for _, block := range plan.Blocks {
			if block.Kind != string(api.Machine) || block.Object != claim.machine {
				continue
			}
			held := material.of(block.ID)
			if _, pinned := held[claim.knownHostsRef]; pinned {
				return held
			}
		}
		return material.of("")
	}
}

func pinnedHostQualifier(claim hostKeyedClaim, material map[string]secrets.Material) (infrastructureservices.Qualifier, error) {
	bound, found := material[claim.knownHostsRef]
	if !found {
		return infrastructureservices.Qualifier{}, planHostKeyUnreadable.Fail("the Secret is not bound", "")
	}
	value, found := bound.Part(secrets.ValuePart)
	if !found || len(value) == 0 {
		return infrastructureservices.Qualifier{}, planHostKeyUnreadable.Fail("the Secret carries no material", "")
	}
	defer clear(value)
	return machine.SSHHostKeyQualifier(string(value), claim.address, claim.port)
}

// hostClaims is every socket claim this context places on one host: through
// names the Machine each claim reaches it by over SSH, empty for a claim placed
// on the controller, and endpoint is where an SSH host is reached.
type hostClaims struct {
	endpoint string
	claims   []infrastructureservices.HostReservation
	through  []string
}

// name is how a refusal names the host two conflicting claims share: the
// controller, or an SSH host by its Machine, and each Machine through which
// either claim reaches that host over SSH when it is not the host's own name,
// so an operator sees why two Machines' services meet. A claim is found by the
// kind and service the refusal names it by.
func (h *hostClaims) name(conflict infrastructureservices.SocketConflict) string {
	var machines []string
	for _, claim := range []infrastructureservices.HostReservation{conflict.First, conflict.Second} {
		index := slices.IndexFunc(h.claims, func(held infrastructureservices.HostReservation) bool {
			return held.Kind == claim.Kind && held.Service == claim.Service
		})
		name := string(api.Machine) + "/" + h.through[index]
		if h.through[index] != "" && !slices.Contains(machines, name) {
			machines = append(machines, name)
		}
	}
	slices.Sort(machines)
	switch {
	case h.endpoint == "" && len(machines) == 0:
		return "the controller"
	case h.endpoint == "" && len(machines) == 1:
		return "the controller, which " + machines[0] + " reaches over SSH"
	case h.endpoint == "":
		return "the controller, which " + strings.Join(machines, " and ") + " both reach over SSH"
	case len(machines) == 1:
		return "the SSH host " + machines[0]
	}
	return "the SSH host at " + h.endpoint + ", which " + strings.Join(machines, " and ") + " both reach"
}

func socketConflict(conflict infrastructureservices.SocketConflict, host string) error {
	return planSocketConflict.Fail(
		"this context's "+conflict.First.Kind+" "+conflict.First.Service+" at "+conflict.FirstSocket+" and "+
			conflict.Second.Kind+" "+conflict.Second.Service+" at "+conflict.SecondSocket+" cannot both listen on "+host,
		"give one of them another bind address or port")
}

// templateDelimiters open a Jinja expression, statement and comment. No request
// Bootwright plans carries one of its own, so one there came from a value.
var templateDelimiters = []string{"{{", "{%", "{#"}

// ansibleReservedKeys are the keys ansible-core decodes an object holding one
// of as a typed value, so no runner can hand a request keyed by one as data.
// They are the keys ansible.ExtraVariables refuses.
var ansibleReservedKeys = []string{"__ansible_type", "__ansible_unsafe", "__ansible_vault"}

// RefuseTemplateDelimiters refuses every block whose request holds a template
// delimiter in a string or a mapping key, or a key ansible-core reserves,
// whatever its stage, with one diagnostic per block naming the first such
// field and how many more hold one. A runner already hands every string to
// Ansible as data; this keeps a value that would be code there, or that no
// runner could encode, out of a plan at all.
func RefuseTemplateDelimiters(contextName string, definitions []reconciliation.BlockDefinition) error {
	return refuseTemplateValues(contextName, contextCommand(contextName, "apply --dry-run"), definitions)
}

// RefuseBoundedTemplateDelimiters refuses a bounded run's requests as
// RefuseTemplateDelimiters refuses a plan's. A bounded run is never planned,
// so its remedy ends with retry, the command that carries the run again.
func RefuseBoundedTemplateDelimiters(contextName, retry string, definitions []reconciliation.BlockDefinition) error {
	return refuseTemplateValues(contextName, retry, definitions)
}

// refuseTemplateValues is the refusal of both, whose remedy ends with retry.
func refuseTemplateValues(contextName, retry string, definitions []reconciliation.BlockDefinition) error {
	var refused []diagnostics.Diagnostic
	for _, definition := range definitions {
		hits := templateHits(definition.Request)
		if len(hits) == 0 {
			continue
		}
		object := definition.Kind + "/" + definition.Object
		message := "the request planned for " + object + " holds " + hits[0].what + " in " + hits[0].where
		if more := len(hits) - 1; more > 0 {
			message += ", and " + strconv.Itoa(more) + " more of its fields hold one"
		}
		var removed []string
		if slices.ContainsFunc(hits, func(hit templateHit) bool { return !hit.reserved }) {
			removed = append(removed, `"{{", "{%" and "{#"`)
		}
		if slices.ContainsFunc(hits, func(hit templateHit) bool { return hit.reserved }) {
			removed = append(removed, `every key named "__ansible_type", "__ansible_unsafe" or "__ansible_vault"`)
		}
		// A plan reads the context's imported input, so the repaired values are
		// imported before the context is planned again.
		remedy := "remove " + strings.Join(removed, " and ") + " from the desired-state values " + object + " is planned from, " +
			"import them with bootwright context update --name " + contextName + " --input-dir <dir>, then run " + retry
		reported := raised(planTemplateValue, message, remedy)
		reported.Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: definition.Kind, Name: definition.Object}
		refused = append(refused, reported)
	}
	if len(refused) == 0 {
		return nil
	}
	slices.SortFunc(refused, func(first, second diagnostics.Diagnostic) int {
		return cmp.Or(strings.Compare(first.Object.Kind, second.Object.Kind), strings.Compare(first.Object.Name, second.Object.Name), strings.Compare(first.Message, second.Message))
	})
	return &diagnostics.Failure{Diagnostics: refused}
}

// templateHit is one field of a request holding a delimiter or a reserved key:
// what it holds, where the field is, and whether that is a reserved key.
type templateHit struct {
	what, where string
	reserved    bool
}

// templateHits reads a request depth-first, keys in sorted order and items in
// index order. A request that does not decode holds none here, because the
// plan refuses its shape itself.
func templateHits(request []byte) []templateHit {
	decoder := json.NewDecoder(bytes.NewReader(request))
	decoder.UseNumber()
	var decoded any
	if decoder.Decode(&decoded) != nil {
		return nil
	}
	var hits []templateHit
	collectTemplateHits(decoded, "", &hits)
	return hits
}

func collectTemplateHits(value any, path string, hits *[]templateHit) {
	switch typed := value.(type) {
	case string:
		if marker, index := firstDelimiter(typed); marker != "" {
			where := cmp.Or(path, "the request")
			if strings.Contains(typed, "\n") {
				where = "line " + strconv.Itoa(strings.Count(typed[:index], "\n")+1) + " of " + where
			}
			*hits = append(*hits, templateHit{what: delimiterHeld(marker), where: where})
		}
	case []any:
		for index, item := range typed {
			collectTemplateHits(item, path+"["+strconv.Itoa(index)+"]", hits)
		}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(typed)) {
			if marker, _ := firstDelimiter(key); marker != "" {
				*hits = append(*hits, templateHit{what: delimiterHeld(marker), where: "a key of " + cmp.Or(path, "the request")})
			} else if slices.Contains(ansibleReservedKeys, key) {
				*hits = append(*hits, templateHit{what: "the ansible-core reserved key " + strconv.Quote(key), where: cmp.Or(path, "the request"), reserved: true})
			}
			collectTemplateHits(typed[key], fieldPath(path, key), hits)
		}
	}
}

// fieldPath names a member as a dotted path does, quoting a key that is not
// letters, digits, underscores and hyphens.
func fieldPath(path, key string) string {
	plain := key != "" && strings.Trim(key, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") == ""
	switch {
	case !plain:
		return path + "[" + strconv.Quote(key) + "]"
	case path == "":
		return key
	}
	return path + "." + key
}

func delimiterHeld(marker string) string {
	return "the template delimiter " + strconv.Quote(marker)
}

func firstDelimiter(text string) (string, int) {
	marker, first := "", -1
	for _, delimiter := range templateDelimiters {
		if index := strings.Index(text, delimiter); index >= 0 && (first < 0 || index < first) {
			marker, first = delimiter, index
		}
	}
	return marker, first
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
		return "", planEnvironmentInvalid.Fail("the selected state does not contain exactly one Environment", "repair the input with validate")
	}
	name := environments[0].Spec().Get("controller", "machineRef").Text()
	if name == "" {
		return "", planEnvironmentInvalid.Fail("the Environment declares no controller Machine", "set spec.controller.machineRef")
	}
	return name, nil
}

func dependOnEnrollment(definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
	managed := map[string]bool{}
	for _, definition := range definitions {
		if definition.Family == machine.EnrollmentFamily {
			managed[definition.Object] = true
		}
	}
	for index := range definitions {
		d := &definitions[index]
		if d.Family == machine.EnrollmentFamily {
			continue
		}
		for _, reference := range d.Requires {
			if reference.Kind == string(api.Machine) && reference.Family == machine.HardwareFamily && managed[reference.Object] {
				d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: reference.Object, Family: machine.EnrollmentFamily})
			}
		}
		if d.Family == machine.FirewallFamily && managed[d.Object] {
			d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: d.Object, Family: machine.EnrollmentFamily})
		}
	}
	return definitions
}

func dependOnProvidedUpdates(definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
	updates, hostnames, registrations, times := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, definition := range definitions {
		switch definition.Family {
		case machine.ProvidedUpdateFamily:
			updates[definition.Object] = true
		case machine.ProvidedHostnameFamily:
			hostnames[definition.Object] = true
		case machine.ProvidedRegistrationFamily:
			registrations[definition.Object] = true
		case machine.ProvidedTimeFamily:
			times[definition.Object] = true
		}
	}
	for index := range definitions {
		d := &definitions[index]
		switch d.Family {
		case machine.ProvidedUpdateFamily, machine.ProvidedHostnameFamily, machine.ProvidedTimeFamily, machine.FirewallFamily:
			if updates[d.Object] || hostnames[d.Object] || times[d.Object] {
				d.Exclusive = append(d.Exclusive, "provided-os/"+d.Object)
				slices.Sort(d.Exclusive)
				d.Exclusive = slices.Compact(d.Exclusive)
			}
		}
		switch d.Family {
		case machine.ProvidedRegistrationFamily, machine.ProvidedTimeFamily:
			for _, ref := range d.Requires {
				if ref.Kind == string(api.Machine) && ref.Family == machine.HardwareFamily && hostnames[ref.Object] && machinesStageOrLater(d.Stage) {
					d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: ref.Object, Family: machine.ProvidedHostnameFamily})
				}
			}
		case machine.ProvidedUpdateFamily, machine.ProvidedHostnameFamily, machine.FirewallFamily, machine.EnrollmentFamily:
		default:
			for _, ref := range d.Requires {
				if ref.Kind != string(api.Machine) || ref.Family != machine.HardwareFamily {
					continue
				}
				if updates[ref.Object] {
					d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: ref.Object, Family: machine.ProvidedUpdateFamily})
				}
				if hostnames[ref.Object] && machinesStageOrLater(d.Stage) {
					d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: ref.Object, Family: machine.ProvidedHostnameFamily})
				}
			}
		}
		if d.Family == machine.ProvidedRegistrationFamily || d.Family == machine.ProvidedHostnameFamily || d.Family == machine.FirewallFamily || d.Family == machine.EnrollmentFamily {
			continue
		}
		for _, ref := range slices.Clone(d.Requires) {
			if ref.Kind != string(api.Machine) || ref.Family != machine.HardwareFamily {
				continue
			}
			if registrations[ref.Object] {
				d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: ref.Object, Family: machine.ProvidedRegistrationFamily})
			}
			if times[ref.Object] && d.Family != machine.ProvidedTimeFamily && machinesStageOrLater(d.Stage) {
				d.Requires = append(d.Requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: ref.Object, Family: machine.ProvidedTimeFamily})
			}
		}
	}
	return definitions
}

func machinesStageOrLater(stage reconciliation.Stage) bool {
	stages := reconciliation.Stages()
	return slices.Index(stages, stage) >= slices.Index(stages, reconciliation.StageMachines)
}

func (s Service) preparesWith(scope *reconciliation.PreparationScope, bound CapabilityBinding) bool {
	definition, _ := s.preparationDefinition(scope.Kind)
	return slices.ContainsFunc(definition.Bindings, func(own CapabilityBinding) bool {
		return own.Kind == bound.Kind && own.Implementation == bound.Implementation
	})
}

func preparedClosure(definitions []reconciliation.BlockDefinition, roots map[string]bool) []reconciliation.BlockDefinition {
	byID := make(map[string]reconciliation.BlockDefinition, len(definitions))
	for _, definition := range definitions {
		byID[definition.ID] = definition
	}
	kept := map[string]bool{}
	var pending []string
	for id := range roots {
		pending = append(pending, id)
	}
	for len(pending) != 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if kept[id] {
			continue
		}
		kept[id] = true
		pending = append(pending, byID[id].Dependencies...)
	}
	return slices.DeleteFunc(definitions, func(definition reconciliation.BlockDefinition) bool { return !kept[definition.ID] })
}
