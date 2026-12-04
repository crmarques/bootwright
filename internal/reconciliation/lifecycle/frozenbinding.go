package lifecycle

import (
	"cmp"
	"context"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

func (t operationPlan) presenter(block string) string {
	if _, own := t.plan.Block(block); t.verb == reconciliation.Destroy || t.restoring() && (t.fresh || !own) {
		return t.presents.of(block)
	}
	return ownBinding(t.operation)
}

// bindingHealth is the one reading of the keyring for the frozen bindings a transition reopens.
type bindingHealth struct {
	lost, why, remedy string
	unavailable       error
}

// healthOf: a listing failing as corrupt or undecryptable fails every reopen
// the same way; any other failing listing leaves the keyring unavailable.
func (s Service) healthOf(ctx context.Context, name string, frozen []string) bindingHealth {
	frozen = slices.DeleteFunc(slices.Clone(frozen), func(binding string) bool { return binding == "" })
	if len(frozen) == 0 {
		return bindingHealth{}
	}
	listed, err := s.binder.Bindings(ctx, custody.BindingsRequest{ContextName: name})
	if err != nil {
		if why, unreadable := unreadableMaterial(err); unreadable {
			return bindingHealth{lost: frozen[0], why: why}
		}
		err = listingFailure(err)
		return bindingHealth{unavailable: unavailableKeyring(name, err), remedy: keyringRemedy(name, err)}
	}
	for _, binding := range frozen {
		if !slices.Contains(listed, binding) {
			return bindingHealth{lost: binding, why: "which the context's keyring no longer lists"}
		}
	}
	return bindingHealth{}
}

// unavailableKeyring is the listing's own failure, remedied by the store's exit or the deletion.
func unavailableKeyring(name string, cause error) error {
	cause = listingFailure(cause)
	reported := diagnostics.Of(cause)
	refusal := diagnostics.NewFailureWithRemediation(reported[0].Code, reported[0].Message, "",
		keyringRemedy(name, cause)+", or run "+lostBindingExit(name)+", which abandons what the operation owns where it is")
	if failure, ok := refusal.(*diagnostics.Failure); ok {
		failure.Diagnostics = append(failure.Diagnostics, reported[1:]...)
	}
	return refusal
}

func listingFailure(cause error) error {
	if len(diagnostics.Of(cause)) == 0 {
		return secretstore.Unlisted()
	}
	return cause
}

// keyringRemedy is the store's own way back to a listable keyring.
func keyringRemedy(name string, cause error) string {
	remedy := "restore access to the context's keyring and repeat the command"
	if reported := diagnostics.Of(cause); len(reported) != 0 {
		remedy = cmp.Or(reported[0].Remediation, diagnostics.DefaultRemediationFor(reported[0].Code, name), remedy)
	}
	return remedy
}

func (s engine) refuseBindingHealth(ctx context.Context, name string, decided operationPlan, read basis) error {
	health := s.healthOf(ctx, name, decided.ledger("").Strict)
	switch {
	case health.unavailable != nil:
		return health.unavailable
	case health.lost != "":
		return s.lostBinding(ctx, name, decided, read, health.lost, health.why)
	}
	return nil
}

// unreopenable reports a failed reopen as a lost binding where the keyring
// proves it lost, and anything else as it failed.
func (s engine) unreopenable(ctx context.Context, name string, decided operationPlan, binding string, cause error) error {
	if ctx.Err() != nil {
		return cause
	}
	if why, unreadable := unreadableMaterial(cause); unreadable {
		return s.lostBinding(ctx, name, decided, decided.basis, binding, why)
	}
	if health := s.healthOf(ctx, name, []string{binding}); health.lost != "" {
		return s.lostBinding(ctx, name, decided, decided.basis, binding, health.why)
	}
	return cause
}

// unreadableMaterial says why a keyring failure proves a binding lost: the
// keyring reports its material corrupt or undecryptable. Anything else proves
// nothing about the binding.
func unreadableMaterial(err error) (string, bool) {
	if reported := diagnostics.Of(err); len(reported) != 0 {
		switch reported[0].Code {
		case "secret.store.corrupt", "secret.store.crypto":
			return "whose material the context's keyring cannot read: " + reported[0].Message, true
		}
	}
	return "", false
}

// lostBinding refuses the transition once the context still holds the
// operation it was decided over, in the state it read. Only an invocation that
// moved the context on releases a binding an operation names, so a binding
// released since the decision reports that change instead.
func (s engine) lostBinding(ctx context.Context, name string, decided operationPlan, read basis, binding, why string) error {
	err := s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		store := s.store(view)
		index, err := store.Index(ctx)
		if err != nil {
			return err
		}
		current := basis{operation: index.Current}
		if current.operation != "" {
			operation, err := store.ReadOperation(ctx, current.operation)
			if err != nil {
				return err
			}
			current.state, current.record = operation.State, operation
		}
		if current.operation != read.operation || current.state != read.state {
			return s.contextChanged(decided, read, current)
		}
		return nil
	})
	if err != nil {
		return err
	}
	objects := objectsOf(presentedBy(decided, binding))
	return engineBindingLost.Fail(
		lostBindingMessage(decided.basis.record, observedState(decided.basis.record, decided.plan, decided.basis.blocks), binding, why, objects),
		"run "+lostBindingExit(name)+", which abandons the objects named here where they are: Bootwright supports no restore of a keyring")
}

func presentedBy(decided operationPlan, binding string) reconciliation.Plan {
	held := decided.plan
	if !decided.fresh {
		held = coveredBy(decided.operation, decided.plan, decided.states)
	}
	switch {
	case decided.restoring():
		kept := reconciliation.Plan{Verb: reconciliation.Apply}
		if !decided.fresh && binding == ownBinding(decided.operation) {
			kept.Blocks = slices.Clone(held.Blocks)
		}
		for _, block := range decided.keptSteps() {
			if decided.presents.of(block.ID) == binding {
				kept.Blocks = append(kept.Blocks, block)
			}
		}
		return kept
	case decided.verb == reconciliation.Destroy:
		for _, block := range decided.keptSteps() {
			if block.Kind == string(api.Machine) {
				held.Blocks = append(slices.Clone(held.Blocks), block)
			}
		}
		held.Blocks = slices.DeleteFunc(slices.Clone(held.Blocks), func(block reconciliation.Block) bool { return decided.presents.of(block.ID) != binding })
	}
	return held
}

// lostBindingMessage names the operation that froze the binding, the binding,
// why it cannot be reopened and every object that operation owns, because
// abandoning them is the other exit and nothing lists them once the context is
// deleted.
func lostBindingMessage(operation operationstore.Operation, state reconciliation.OperationState, binding, why string, objects []string) string {
	owned := "that operation, which owns no object"
	if len(objects) != 0 {
		owned = "what that operation owns: " + strings.Join(objects, ", ")
	}
	return "the " + string(operation.Verb) + " " + operation.ID + " (" + string(state) + ") froze the Secret binding " + binding +
		", " + why + "; no other material stands in for it, so nothing continues or removes " + owned
}

// lostBindingExit is the deletion that abandons what an operation owns once its
// frozen binding is lost.
func lostBindingExit(name string) string {
	return "bootwright context delete --name " + name + " --purge --allow-orphans"
}

// objectsOf names each API object a plan's blocks realize, once, in bytewise
// order, so a removal and the operation it removes name the same objects.
func objectsOf(plan reconciliation.Plan) []string {
	objects := make([]string, 0, len(plan.Blocks))
	for _, block := range plan.Blocks {
		objects = append(objects, block.Kind+"/"+block.Object)
	}
	slices.Sort(objects)
	return slices.Compact(objects)
}

// frozenReopen is each binding status checks with the objects it presents; a
// destroy whose blocks are all done names none, since it only finalizes.
type frozenReopen struct {
	operation operationstore.Operation
	state     reconciliation.OperationState
	reopens   []reopened
	finalizes bool
}

type reopened struct {
	binding string
	objects []string
}

func (f frozenReopen) bindings() []string {
	var held []string
	for _, reopen := range f.reopens {
		held = append(held, reopen.binding)
	}
	return held
}

func reopensOf(presents presenting, plan reconciliation.Plan) []reopened {
	var reopens []reopened
	for _, binding := range presents.bindings() {
		held := reconciliation.Plan{Blocks: slices.DeleteFunc(slices.Clone(plan.Blocks), func(block reconciliation.Block) bool { return presents.of(block.ID) != binding })}
		if len(held.Blocks) != 0 || binding == presents.lineage {
			reopens = append(reopens, reopened{binding: binding, objects: objectsOf(held)})
		}
	}
	return reopens
}

func frozenReopenOf(ctx context.Context, store OperationStore, capabilities CapabilityResolver) (frozenReopen, error) {
	index, err := store.Index(ctx)
	if err != nil || index.Current == "" {
		return frozenReopen{}, err
	}
	operation, err := store.ReadOperation(ctx, index.Current)
	if err != nil {
		return frozenReopen{}, err
	}
	plan, err := store.ReadPlan(ctx, operation.ID)
	if err != nil {
		return frozenReopen{}, err
	}
	states, err := store.BlockStates(ctx, operation.ID, plan)
	if err != nil {
		return frozenReopen{}, err
	}
	if trimmed(operation) {
		return trimmedReopen(ctx, store, operation, plan, states)
	}
	held := standingOf(operation, plan, states)
	own := classify(operation.Verb, held)
	if operation.Verb == reconciliation.Destroy && (own == transitionSettle || own == transitionRefuse || !held.pending) {
		return frozenReopen{}, nil
	}
	presents := presenting{lineage: firstBinding(operation.Bindings)}
	switch {
	case operation.Verb == reconciliation.Destroy && operation.Source != "":
		folded, err := removalLineage(ctx, store, lineageMember{operation: operation, plan: plan, states: states})
		if err != nil {
			return frozenReopen{}, err
		}
		presents = folded.presenting()
	case operation.Verb == reconciliation.Apply && operation.Predecessor != "":
		if presents, err = appliedPresenting(ctx, store, operation); err != nil {
			return frozenReopen{}, err
		}
	}
	if presents.lineage == "" && len(presents.steps) == 0 {
		return frozenReopen{}, nil
	}
	covered := coveredBy(operation, plan, states)
	if operation.Verb == reconciliation.Destroy || operation.State == reconciliation.OperationDone {
		unread := applyOnlySteps(capabilities, presents, covered)
		covered.Blocks = slices.DeleteFunc(slices.Clone(covered.Blocks), func(block reconciliation.Block) bool { return unread[block.ID] })
	}
	return frozenReopen{
		operation: operation, state: observedState(operation, plan, states), reopens: reopensOf(presents, covered),
		finalizes: operation.Verb == reconciliation.Apply && own == transitionFinalize,
	}, nil
}

// nameBindingHealth names an unhealthy keyring in the refusal's words and
// offers the finalizing apply, which reopens nothing, the store's own remedy
// of an unavailable keyring, and the deletion.
func (s Service) nameBindingHealth(ctx context.Context, name string, result *StatusResult, frozen frozenReopen) {
	if len(frozen.reopens) == 0 {
		return
	}
	health := s.healthOf(ctx, name, frozen.bindings())
	switch {
	case health.unavailable != nil:
		result.Contradictions = append(result.Contradictions, unavailableKeyringMessage(frozen, health.unavailable))
	case health.lost != "":
		for _, reopen := range frozen.reopens {
			if reopen.binding == health.lost {
				result.Contradictions = append(result.Contradictions, lostBindingMessage(frozen.operation, frozen.state, reopen.binding, health.why, reopen.objects))
				break
			}
		}
	default:
		return
	}
	result.NextSteps = []string{lostBindingExit(name)}
	if health.remedy != "" {
		result.NextSteps = []string{health.remedy, lostBindingExit(name)}
	}
	if frozen.finalizes {
		result.NextSteps = append([]string{contextCommand(name, string(reconciliation.Apply))}, result.NextSteps...)
	}
}

func unavailableKeyringMessage(frozen frozenReopen, cause error) string {
	failure := cause.Error()
	if reported := diagnostics.Of(cause); len(reported) != 0 {
		failure = reported[0].Code + ": " + reported[0].Message
	}
	operation := frozen.operation
	return "the context's keyring cannot list its Secret bindings (" + failure + "), so no verb reopens the Secret binding " +
		strings.Join(frozen.bindings(), ", ") + " the " + string(operation.Verb) + " " + operation.ID + " (" + string(frozen.state) + ") froze"
}
