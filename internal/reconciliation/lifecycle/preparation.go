package lifecycle

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type PreparationDefinition struct {
	Automatic func(context.Context, PlanInput, reconciliation.Selection) ([]string, error)
	Kind      string
	Command   string
	Bindings  []CapabilityBinding
	Awaits    func(reconciliation.PreparationScope, api.Catalog, error) bool
	Bearing   EffectBearing
	Validate  func(context.Context, PlanInput, reconciliation.PreparationScope) error
	Advance   func(context.Context, PreparationAdvance) error
}

type PreparationAdvance struct {
	AppliedEvidence func(context.Context, string, string) ([]BlockEvidence, error)
	Scope           reconciliation.PreparationScope
	Context         ContextIdentity
	State           *compilation.State
	Before          *compilation.State
	Owned           reconciliation.Plan
	Fresh           reconciliation.Plan
}

type PrepareRequest struct {
	ContextName          string
	Kind                 string
	Targets              []string
	PreparePrerequisites bool
	SkipConfirmation     bool
}

func validPreparationDefinition(d PreparationDefinition) bool {
	return d.Command != "" && d.Validate != nil && d.Advance != nil && d.Bearing != nil && len(d.Bindings) != 0
}

func (s Service) preparationDefinition(kind string) (PreparationDefinition, bool) {
	return preparationDefinitionOf(s.options.Preparations, kind)
}

func preparationDefinitionOf(definitions []PreparationDefinition, kind string) (PreparationDefinition, bool) {
	for _, definition := range definitions {
		if definition.Kind == kind {
			return definition, true
		}
	}
	return PreparationDefinition{}, false
}

func (s Service) Prepare(ctx context.Context, request PrepareRequest) (*OperationResult, error) {
	scope, err := s.requestedPreparation(request)
	if err != nil {
		return nil, err
	}
	return s.serving(command{preparation: s.explicitPreparationOf(scope, false)}).applyWithin(ctx, ApplyRequest{ContextName: request.ContextName, SkipConfirmation: request.SkipConfirmation}, scope)
}

func (s Service) PlanPreparation(ctx context.Context, request PrepareRequest) (*PlanResult, error) {
	scope, err := s.requestedPreparation(request)
	if err != nil {
		return nil, err
	}
	return s.serving(command{preparation: s.explicitPreparationOf(scope, true)}).planWithin(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: request.ContextName}, scope)
}

func (s Service) requestedPreparation(request PrepareRequest) (*reconciliation.PreparationScope, error) {
	definition, found := s.preparationDefinition(request.Kind)
	if !found {
		return nil, prepareUnsupported.Fail("the preparation owner is not registered", "")
	}
	targets := slices.Clone(request.Targets)
	slices.Sort(targets)
	return s.admitPreparation(reconciliation.PreparationScope{Kind: request.Kind, Command: definition.Command, Targets: slices.Compact(targets), PreparePrerequisites: request.PreparePrerequisites})
}

func (s Service) admitPreparation(scope reconciliation.PreparationScope) (*reconciliation.PreparationScope, error) {
	if err := scope.Validate(); err != nil {
		return nil, prepareRefused.Fail(err.Error(), "")
	}
	definition, found := s.preparationDefinition(scope.Kind)
	if !found || !validPreparationDefinition(definition) || !definition.admitsCommand(scope.Command) {
		return nil, prepareUnsupported.Fail("this executable has no registered preparation for "+scope.Kind, "")
	}
	return &scope, nil
}

func (s Service) planningBindings(scope *reconciliation.PreparationScope) []CapabilityBinding {
	if scope == nil {
		return s.capabilities.Bindings()
	}
	if scope.PreparePrerequisites {
		return s.capabilities.Bindings()
	}
	definition, _ := s.preparationDefinition(scope.Kind)
	return slices.Clone(definition.Bindings)
}

type preparationResolver struct {
	CapabilityResolver
	bindings []CapabilityBinding
}

func (r preparationResolver) Bindings() []CapabilityBinding { return slices.Clone(r.bindings) }

func (s Service) preparationOwned(ctx context.Context, view View, scope reconciliation.PreparationScope) (reconciliation.Plan, error) {
	store := s.store(view)
	index, err := store.Index(ctx)
	if err != nil || index.Current == "" {
		return reconciliation.Plan{}, err
	}
	operation, err := store.ReadOperation(ctx, index.Current)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	if operation.Verb != reconciliation.Apply {
		if trimmed(operation) && scope.Command == string(reconciliation.Apply) {
			chain, err := restoredLineage(ctx, store, operation)
			if err != nil {
				return reconciliation.Plan{}, err
			}
			return chain.ownedPlan()
		}
		if trimmed(operation) {
			return reconciliation.Plan{}, refuseTrimmed(view.Identity().Name, operation)
		}
		if operation.Verb == reconciliation.Destroy && operation.State == reconciliation.OperationDone {
			return reconciliation.Plan{}, nil
		}
		return reconciliation.Plan{}, prepareRefused.Fail("a preparation cannot replace a removal", "")
	}
	frozen, err := store.ReadPlan(ctx, operation.ID)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	chain, err := lineageOf(ctx, store, lineageMember{operation: operation, plan: frozen})
	if err != nil {
		return reconciliation.Plan{}, err
	}
	return chain.plan()
}

func (s Service) retainPreparedOwnership(ctx context.Context, view View, definitions []reconciliation.BlockDefinition, scope *reconciliation.PreparationScope) ([]reconciliation.BlockDefinition, []string, error) {
	if scope == nil {
		return definitions, nil, nil
	}
	owned, err := s.preparationOwned(ctx, view, *scope)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(owned.Blocks))
	for _, block := range owned.Blocks {
		ids = append(ids, block.ID)
		if !slices.ContainsFunc(definitions, func(d reconciliation.BlockDefinition) bool { return d.ID == block.ID }) {
			definition := block.BlockDefinition
			for _, binding := range s.capabilities.Bindings() {
				if binding.Kind == block.Kind && binding.Implementation == block.Implementation {
					definition.Family = binding.family()
					break
				}
			}
			definitions = append(definitions, definition)
		}
	}
	return definitions, ids, nil
}

func (s Service) validatePreparationScope(ctx context.Context, input PlanInput) error {
	if input.Preparation == nil {
		return nil
	}
	definition, _ := s.preparationDefinition(input.Preparation.Kind)
	return definition.Validate(ctx, input, *input.Preparation)
}

func (d decider) admitPreparationCommand(frozen reconciliation.Plan, operation operationstore.Operation) error {
	if operation.Verb != reconciliation.Apply || operation.State == reconciliation.OperationDone {
		return nil
	}
	if reflect.DeepEqual(frozen.Preparation, d.preparation) {
		return nil
	}
	held, requested := frozen.Preparation, d.preparation
	if held != nil && requested != nil {
		definition, ok := d.preparationDefinition(held.Kind)
		if held.Command == string(reconciliation.Apply) && ok && definition.Automatic != nil &&
			requested.Kind == held.Kind && requested.Command == definition.Command {
			if samePreparationEffects(held, requested) {
				return nil
			}
			exact := *held
			exact.Command = definition.Command
			return prepareRefused.Fail("the targets and prerequisite selection must match the unfinished automatic preparation",
				preparationScopeCommand(operation.Context, exact, "--dry-run"))
		}
		return prepareRefused.Fail("this command or scope does not match the unfinished preparation", d.preparationCommand(operation.Context, frozen))
	}
	if held != nil {
		return prepareRefused.Fail("the unfinished operation is a frozen preparation and cannot become an installation", d.preparationCommand(operation.Context, frozen))
	}
	return prepareRefused.Fail("finish or remove the current operation before starting preparation", "continue its recorded command or destroy it with its original executable")
}

func samePreparationEffects(held, requested *reconciliation.PreparationScope) bool {
	return held.Kind == requested.Kind && held.PreparePrerequisites == requested.PreparePrerequisites && slices.Equal(held.Targets, requested.Targets)
}

func (s Service) explicitPreparationOf(scope *reconciliation.PreparationScope, preview bool) explicitPreparation {
	definition, _ := s.preparationDefinition(scope.Kind)
	if definition.Automatic == nil {
		return explicitPreparation{}
	}
	return explicitPreparation{scope: scope, preview: preview}
}

func (s engine) preparationRetry(name, fallback string, flags ...string) string {
	if s.command.preparation.scope == nil {
		return fallback
	}
	if s.command.preparation.preview && !slices.Contains(flags, "--dry-run") {
		flags = append(flags, "--dry-run")
	}
	return preparationScopeCommand(name, *s.command.preparation.scope, flags...)
}

func (d decider) preparationCommand(name string, plan reconciliation.Plan) string {
	if plan.Preparation == nil {
		return contextCommand(name, string(plan.Verb), authorizing(plan)...)
	}
	definition, ok := d.preparationDefinition(plan.Preparation.Kind)
	if !ok {
		return "use the executable that registered this preparation"
	}
	if plan.Preparation.Command == string(reconciliation.Apply) {
		return contextCommand(name, string(reconciliation.Apply))
	}
	explicit := *plan.Preparation
	explicit.Command = definition.Command
	return preparationScopeCommand(name, explicit)
}

func (d decider) completedRestore(ctx context.Context, view View, operation operationstore.Operation, chain lineage, owned, added reconciliation.Plan) error {
	removal, found := chain.restoredByHead()
	if !found {
		return engineRecordsDamaged.Fail("the restoring preparation "+operation.ID+" has no completed staged destroy in its lineage", "")
	}
	restorable := append(slices.Clone(removal.takenBack), chain.unstarted()...)
	var unknown []string
	for _, block := range added.Blocks {
		if !slices.Contains(restorable, block.ID) {
			unknown = append(unknown, block.ID)
		}
	}
	if len(unknown) != 0 {
		name := view.Identity().Name
		return applyRestoreAddsNew.Fail("the selected input declares the step "+strings.Join(unknown, ", ")+", which no staged destroy of this context took back, and the apply after the restoring preparation "+operation.ID+" re-creates only what one took back",
			"restore without it by importing an input that does not declare it and running "+d.planner.preparationRetry(name, contextCommand(name, string(reconciliation.Apply)))+", or take back the whole context with "+contextCommand(name, "destroy --dry-run"))
	}
	return d.proofs.restoreProved(ctx, view, chain, owned, added)
}

func (d decider) preparationAddition(ctx context.Context, view View, store recordReader, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, proveCustody bool) (*additiveAdmission, error) {
	if operation.Verb != reconciliation.Apply || operation.State != reconciliation.OperationDone || (frozen.Preparation == nil && d.preparation == nil) {
		return nil, nil
	}
	if incomplete, err := unfinishedOver(ctx, store, operation, frozen, states); err != nil {
		return nil, err
	} else if len(incomplete) != 0 {
		return nil, refusal(prepareRefused.Fail("preparation has incomplete effects", unfinishedApplyExits(view)))
	}
	state, err := d.sources.compile(ctx, view)
	if err != nil {
		return nil, err
	}
	var before *compilation.State
	if inputDrift(view, operation) != "" {
		previous, _, ok := d.compiledBoth(ctx, view, operation)
		if !ok {
			return nil, refusal(prepareRefused.Fail("the preparation input cannot be compared with its recorded revision", d.changeRemedy(view)))
		}
		before = previous
	}
	if err := d.planner.refuseUnsupported(state, d.preparation); err != nil {
		return nil, refusal(err)
	}
	chain, err := lineageOf(ctx, store, lineageMember{operation: operation, plan: frozen, states: states})
	if err != nil {
		return nil, err
	}
	pendable, err := d.planner.pendable(ctx, view, state, d.selection, false, chain.definitions())
	if err != nil {
		return nil, verdict(err)
	}
	fresh, binding, err := d.planner.planFrom(ctx, view, state, d.preparation, pendable)
	if err != nil {
		return nil, verdict(err)
	}
	owned, err := chain.plan()
	if err != nil {
		return nil, err
	}
	change := admitChange(owned, changeOwnership{states: chain.states()}, fresh, desiredstate.FieldDelta{}, changePrepared)
	if len(change.unclaimed) != 0 {
		return nil, refusal(prepareRefused.Fail(fmt.Sprintf("preparation transition would change owned block %s", change.unclaimed[0].Block), d.changeRemedy(view)))
	}
	if !change.claimsAny(claimAdd) {
		return nil, nil
	}
	scope := frozen.Preparation
	if d.preparation != nil {
		scope = d.preparation
	}
	definition, found := d.preparationDefinition(scope.Kind)
	if !found || !validPreparationDefinition(definition) || !definition.admitsCommand(scope.Command) {
		return nil, refusal(prepareUnsupported.Fail("the preparation owner is not registered or is incomplete", ""))
	}
	added, err := reconciliation.AdditiveOver(fresh, chain.members()...)
	if err != nil {
		return nil, err
	}
	if err := d.planner.refuseUnremovable(added); err != nil {
		return nil, err
	}
	if err := definition.Advance(ctx, PreparationAdvance{AppliedEvidence: d.planner.planInput(view, state, binding.controller, d.preparation).AppliedEvidence, Scope: *scope, Context: view.Identity(), State: state, Before: before, Owned: owned, Fresh: fresh}); err != nil {
		return nil, verdict(err)
	}
	merged, err := chain.merged(added)
	if err != nil {
		return nil, err
	}
	if added, merged, err = (Service{capabilities: d.capabilities}).mergedColumns(chain, added, merged); err != nil {
		return nil, err
	}
	if err := d.planner.refuseUnfitRemoval(ctx, merged); err != nil {
		return nil, err
	}
	admission := &additiveAdmission{plan: added, merged: merged, secrets: binding.secrets, controller: binding.controller, preparedBinding: &binding, warnings: change.warnings(), presents: chain.presenting()}
	if operation.Restores != "" {
		if err := d.completedRestore(ctx, view, operation, chain, owned, added); err != nil {
			return nil, refusal(err)
		}
		return admission, nil
	}
	if proveCustody {
		if err := d.proofs.custodyProved(ctx, view, chain, added); err != nil {
			return nil, err
		}
	}
	return admission, nil
}
