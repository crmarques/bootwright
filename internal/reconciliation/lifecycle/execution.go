package lifecycle

import (
	"context"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func (s Service) Apply(ctx context.Context, request ApplyRequest) (*OperationResult, error) {
	fixed, err := planCommandOf(reconciliation.Apply, request.Command)
	if err != nil {
		return nil, err
	}
	return s.serving(fixed).applyWithin(ctx, request, nil)
}

func (s engine) applyWithin(ctx context.Context, request ApplyRequest, scope *reconciliation.PreparationScope) (*OperationResult, error) {
	ctx = operationstore.WithProofRenewalBudget(ctx)
	selection, err := reconciliation.ParseSelection(request.Stages, request.Until)
	if err == nil {
		selection, err = selection.WithTargets(request.Clusters, request.Machines)
	}
	if err != nil {
		return nil, err
	}
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	request.ContextName, err = s.resolve(ctx, request.ContextName)
	if err != nil {
		return nil, err
	}
	verb := "apply"
	if scope != nil {
		verb = "prepare"
	}
	s.journal = &invocationJournal{admission: operationstore.JournalAdmission{
		Verb:  verb,
		Scope: operationstore.JournalScope{Stages: selection.Stages, Until: selection.Until, Clusters: selection.Clusters, Machines: selection.Machines, Preparation: scope},
	}}
	result, err := s.applyPrepared(ctx, request, selection, scope)
	s.closeJournal(ctx, result, err)
	return result, err
}

// Destroy removes what an apply recorded as owned. It accepts no stage
// selection: a removal covers exactly the effects that exist.
func (s Service) Destroy(ctx context.Context, request DestroyRequest) (*OperationResult, error) {
	fixed, err := destroyCommandOf(request.Command)
	if err != nil {
		return nil, err
	}
	return s.serving(fixed).destroy(ctx, request)
}

func (s engine) destroy(ctx context.Context, request DestroyRequest) (*OperationResult, error) {
	if s.options.BeginPrompts != nil {
		var end func()
		ctx, end = s.options.BeginPrompts(ctx)
		defer end()
	}
	s.journal = &invocationJournal{admission: operationstore.JournalAdmission{Verb: string(reconciliation.Destroy)}}
	result, err := s.mutate(ctx, reconciliation.Destroy, request.ContextName, reconciliation.Selection{}, request.Authorizations, request.SkipConfirmation, request.Unattended, request.SSH.Borrowed(), nil)
	s.closeJournal(ctx, result, err)
	return result, err
}

func (s engine) mutate(ctx context.Context, verb reconciliation.Verb, contextName string, selection reconciliation.Selection, authorizations []string, skipConfirmation, unattended, borrowed bool, scope *reconciliation.PreparationScope) (*OperationResult, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	if borrowed {
		return nil, BorrowedSSHRefusal()
	}
	name, err := s.resolve(ctx, contextName)
	if err != nil {
		return nil, err
	}
	if verb == reconciliation.Apply {
		if updates, err := s.updateFirst(ctx, name, skipConfirmation); err != nil || updates != nil {
			return updates, err
		}
	}
	decided, identity, stranded, err := s.decideSettled(ctx, name, verb, selection, scope)
	if err != nil {
		return nil, err
	}
	tokens, rebinds, err := splitRebinds(name, decided, authorizations)
	if err != nil {
		return nil, err
	}
	if s.command.expectPlan != "" && len(rebinds) != 0 {
		return nil, engineInputInvalid.Fail("--expect-plan cannot attest an explicit credential rebind", "")
	}
	// If finalization leads to a new flow, guard even its bookkeeping writes.
	finalized, marked := decided.finalize, decided
	if decided.finalize {
		check, err := s.startAfterFinalization(ctx, identity, verb, selection, scope, decided)
		if err != nil {
			return nil, err
		}
		if check != nil {
			return s.finishBeforeStart(ctx, identity, decided, selection, check)
		}
		if decided, identity, err = s.finalizeFirst(ctx, name, verb, selection, decided, scope); err != nil {
			return nil, err
		}
	}
	if err := s.refuseUnneededTokens(name, decided, marked); err != nil {
		return nil, err
	}
	// Recover abandoned registration without starting an operation.
	if decided.unclaimed {
		s.configureJournal(decided, nil, nil, "not-required")
		if err := s.releaseUnclaimed(ctx, name, decided); err != nil {
			return nil, err
		}
		return settled(identity, operationPlan{verb: verb}, RecoveredRelease), nil
	}
	if decided.noop {
		return s.finishSettled(ctx, name, decided, identity, finalized, stranded)
	}

	if err := s.refuseBindingHealth(ctx, name, decided, decided.basis); err != nil {
		return nil, err
	}
	if err := s.proveShared(ctx, name, decided); err != nil {
		return nil, err
	}
	if err := s.admitApply(ctx, name, decided); err != nil {
		return nil, err
	}
	if decided.remains, err = s.remainsIn(ctx, name, decided); err != nil {
		return nil, err
	}
	// An authorization refusal names steps the operator has already seen.
	if err := s.present(ctx, name, decided); err != nil {
		return nil, err
	}
	if !confirm.Required(s.options.Confirmer).Interactive() {
		unattended = true
	}
	if err := s.authorized(name, decided, tokens, unattended); err != nil {
		return nil, err
	}
	if decided, err = s.admitRebinds(ctx, name, decided, rebinds); err != nil {
		return nil, err
	}
	if err := s.confirmStart(ctx, identity, decided, skipConfirmation); err != nil {
		return nil, err
	}
	confirmation := "interactive"
	if skipConfirmation || unattended {
		confirmation = "unattended"
	}
	s.configureJournal(decided, tokens, rebinds, confirmation)
	var check func(View) error
	if s.startsFlow(decided) {
		check, err = s.startFor(ctx, identity, decided)
		if err != nil {
			return nil, err
		}
	}
	return s.execute(ctx, name, decided, check)
}

// decideSettled decides a destroy again once it settled an unfinished update.
func (s engine) decideSettled(ctx context.Context, name string, verb reconciliation.Verb, selection reconciliation.Selection, scope *reconciliation.PreparationScope) (operationPlan, ContextIdentity, []string, error) {
	// A settle can release only bindings listed before it read pristine evidence.
	var stranded []string
	if verb == reconciliation.Destroy {
		stranded = s.held(ctx, name)
	}
	decided, identity, err := s.decideShared(ctx, name, verb, selection, scope)
	if err != nil || verb != reconciliation.Destroy || decided.basis.update == nil || decided.basis.update.unfinished == "" {
		return decided, identity, stranded, err
	}
	if s.command.expectPlan != "" {
		return operationPlan{}, ContextIdentity{}, nil, reviewMoved(verb, name, "the context has an unsettled credential update")
	}
	if err := s.settleUpdateBeforeDestroy(ctx, name); err != nil {
		return operationPlan{}, ContextIdentity{}, nil, err
	}
	stranded = s.held(ctx, name)
	decided, identity, err = s.decideShared(ctx, name, verb, selection, scope)
	return decided, identity, stranded, err
}

func (s engine) confirmStart(ctx context.Context, identity ContextIdentity, decided operationPlan, skipConfirmation bool) error {
	if err := s.adviseStartPower(ctx, identity, decided); err != nil {
		return err
	}
	if !skipConfirmation {
		binding, err := s.planBinding(decided)
		if err != nil {
			return err
		}
		question := confirm.Question{Kind: confirm.Kind(decided.verb), Context: identity.Name, Plan: binding}
		if err := confirm.Required(s.options.Confirmer).Confirm(ctx, question); err != nil {
			return err
		}
	}
	return s.promptStart(ctx, identity.Name, decided)
}

func (s engine) admitApply(ctx context.Context, name string, decided operationPlan) error {
	if decided.verb != reconciliation.Apply || !s.admitsInvocations() {
		return nil
	}
	return s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		return s.admitApplyView(ctx, view, decided)
	})
}

func (s engine) admitApplyView(ctx context.Context, view View, decided operationPlan) error {
	if err := s.proveInvocationIdentity(view.Identity()); err != nil {
		return err
	}
	if decided.verb != reconciliation.Apply || !s.admitsInvocations() {
		return nil
	}
	state, err := s.compile(ctx, view)
	if err != nil {
		return err
	}
	_, err = invocationRows(ctx, s.options.Admissions, admissionRequest(view.Identity(), state.Effective(), decided, false))
	return err
}

// admissionRequest carries the starting blocks of one invocation and the
// ownership its recorded states prove.
func admissionRequest(identity ContextIdentity, catalog api.Catalog, decided operationPlan, dryRun bool) AdmissionRequest {
	owned := map[string]ObjectOwnership{}
	for _, block := range decided.plan.Blocks {
		if current := decided.states.Of(block.ID); current != reconciliation.BlockPending {
			recordOwnership(owned, block, reconciliation.Apply, current)
		}
	}
	return AdmissionRequest{ContextName: identity.Name, ContextOwnershipID: identity.OwnershipID, Catalog: catalog, Plan: decided.plan,
		Starting: decided.starting(), Owned: owned, States: decided.states, DryRun: dryRun}
}

// BorrowedSSHRefusal keeps preview and execution on the same access contract.
func BorrowedSSHRefusal() error {
	return engineBorrowedSSH.Fail("borrowed SSH credentials are unsupported for lifecycle operations",
		"")
}
