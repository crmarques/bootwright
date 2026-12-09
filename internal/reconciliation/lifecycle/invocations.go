package lifecycle

import (
	"context"
	"errors"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func (j *invocationJournal) admitsApply() bool {
	return j != nil && (j.admission.Verb == "apply" || j.admission.Verb == "prepare")
}

// proveInvocationIdentity holds every phase to its first phase's identity.
func (s engine) proveInvocationIdentity(identity ContextIdentity) error {
	if j := s.journal; j.admitsApply() && j.bound != nil &&
		(j.bound.Incarnation != identity.Incarnation || j.bound.OwnershipID != identity.OwnershipID || j.bound.Revision != identity.Revision) {
		return enginePlanMoved.Fail("the selected revision or context identity changed between phases of this apply",
			"review the context and repeat the command")
	}
	return nil
}

func (s engine) admitInvocation(ctx context.Context, tx Transaction, store OperationStore, operation operationstore.Operation, plan reconciliation.Plan, fresh bool) error {
	j := s.journal
	if !j.admitsApply() {
		return nil
	}
	identity := tx.Identity()
	if err := s.proveInvocationIdentity(identity); err != nil {
		return err
	}
	if err := store.AdmitApplyCapacity(ctx, operation, plan, fresh); err != nil {
		return atTheBound(ctx, tx, store, reconciliation.Apply, err)
	}
	j.bound = &identity
	return nil
}

// A rebind can issue custody material before the execution transaction.
func (s engine) admitContinuingRebind(ctx context.Context, name string, decided operationPlan, check func(View) error) error {
	return s.mutateAdmitted(ctx, name, check, func(tx Transaction) error {
		store := s.store(tx)
		changed := func(current basis) error { return s.contextChanged(decided, decided.basis, current) }
		operation, plan, _, err := s.verifyBasis(ctx, store, decided.basis, changed)
		if err != nil {
			return err
		}
		if err := s.verifyContinuation(ctx, tx, operation, decided.executionProof, nil); err != nil {
			return err
		}
		if err := s.admitInvocation(ctx, tx, store, operation, plan, false); err != nil {
			return err
		}
		s.admitJournal(ctx, tx, operation.ID)
		return nil
	})
}

func (s engine) admitRemovalRebind(ctx context.Context, name string, decided operationPlan, check func(View) error) error {
	return s.mutateAdmitted(ctx, name, check, func(tx Transaction) error {
		changed := func(current basis) error { return s.contextChanged(decided, decided.basis, current) }
		operation, _, _, err := s.verifyBasis(ctx, s.store(tx), decided.basis, changed)
		if err != nil {
			return err
		}
		if decided.fresh {
			operation.ID = ""
		}
		s.admitJournal(ctx, tx, operation.ID)
		return nil
	})
}

func (s engine) invocationContext(ctx context.Context) context.Context {
	if j := s.journal; j != nil && j.ticket.Sequence() != 0 {
		return operationstore.WithInvocation(ctx, j.ticket.Sequence())
	}
	return ctx
}

func operationInvocationOutcome(ctx context.Context, result *OperationResult, cause error) operationstore.InvocationOutcome {
	outcome := operationstore.InvocationSucceeded
	switch {
	case errors.Is(cause, context.Canceled), errors.Is(cause, context.DeadlineExceeded), cause != nil && ctx.Err() != nil:
		outcome = operationstore.InvocationCanceled
	case result != nil && result.Receipt.State == string(reconciliation.OperationUnknown):
		outcome = operationstore.InvocationUnknown
	case cause != nil:
		outcome = operationstore.InvocationFailed
	case result != nil && result.Receipt.State == string(reconciliation.OperationPaused):
		outcome = operationstore.InvocationPaused
	case result == nil || result.Receipt.State != string(reconciliation.OperationDone):
		outcome = operationstore.InvocationUnknown
	}
	return outcome
}
