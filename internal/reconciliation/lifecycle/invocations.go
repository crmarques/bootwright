package lifecycle

import (
	"context"
	"errors"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// applyInvocation spans automatic preparation and installation.
type applyInvocation struct {
	receipt     operationstore.ApplyInvocation
	incarnation string
}

func newApplyInvocation(selection reconciliation.Selection, explicit *reconciliation.PreparationScope) *applyInvocation {
	entry := "apply"
	if explicit != nil {
		entry = "prepare"
	}
	return &applyInvocation{receipt: operationstore.ApplyInvocation{
		EntryPoint: entry, Stages: selection.Stages, Until: selection.Until,
		Clusters: selection.Clusters, Machines: selection.Machines, Preparation: explicit,
	}}
}

func (s engine) proveInvocationIdentity(identity ContextIdentity) error {
	if a := s.invocation; a != nil && a.receipt.Sequence != 0 &&
		(a.incarnation != identity.Incarnation || a.receipt.OwnershipID != identity.OwnershipID || a.receipt.Revision != identity.Revision) {
		return enginePlanMoved.Fail("the selected revision or context identity changed between phases of this apply",
			"review the context and repeat the command")
	}
	return nil
}

func (s engine) admitInvocation(ctx context.Context, tx Transaction, store OperationStore, operation operationstore.Operation, plan reconciliation.Plan, fresh bool) error {
	a := s.invocation
	if a == nil {
		return nil
	}
	identity := tx.Identity()
	if err := s.proveInvocationIdentity(identity); err != nil {
		return err
	}
	a.receipt.Revision, a.incarnation = identity.Revision, identity.Incarnation
	a.receipt.OwnershipID = identity.OwnershipID
	sequence, err := store.AdmitApplyInvocation(ctx, a.receipt, operation, plan, fresh)
	if err != nil {
		return atTheBound(ctx, tx, store, reconciliation.Apply, err)
	}
	a.receipt.Sequence = sequence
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
		return s.admitInvocation(ctx, tx, store, operation, plan, false)
	})
}

func (s engine) invocationContext(ctx context.Context) context.Context {
	if a := s.invocation; a != nil && a.receipt.Sequence != 0 {
		return operationstore.WithApplyInvocation(ctx, a.receipt.Sequence)
	}
	return ctx
}

func (s engine) closeInvocation(ctx context.Context, name string, result *OperationResult, cause error) error {
	a := s.invocation
	if a.receipt.Sequence == 0 {
		return nil
	}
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
	recording := recordingContext(ctx)
	err := s.workspace.AwaitLifecycle(ctx, name, func(tx Transaction) error {
		if tx.Identity().Incarnation != a.incarnation || tx.Identity().OwnershipID != a.receipt.OwnershipID {
			return enginePlanMoved.Fail("the context was replaced before this apply could record its outcome",
				"review the context and its lifecycle history")
		}
		return s.store(tx).FinishApplyInvocation(recording, a.receipt.Sequence, outcome)
	})
	if err != nil {
		return beside(engineInvocationOutcomeUnrecorded.Fail("the apply could not confirm publication of its invocation outcome", ""), err)
	}
	return nil
}
