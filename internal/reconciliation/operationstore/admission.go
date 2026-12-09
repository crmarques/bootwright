package operationstore

import (
	"context"
	"sync/atomic"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type InvocationOutcome uint8

const (
	InvocationOpen InvocationOutcome = iota
	InvocationSucceeded
	InvocationPaused
	InvocationFailed
	InvocationCanceled
	InvocationUnknown
)

func (o InvocationOutcome) String() string {
	return [...]string{"outcome-unrecorded", "succeeded", "paused", "failed", "canceled", "unknown"}[o]
}

type invocationKey struct{}

// WithInvocation carries the journal admission registration and attempts name.
func WithInvocation(ctx context.Context, sequence int) context.Context {
	return context.WithValue(ctx, invocationKey{}, sequence)
}

func invocationFrom(ctx context.Context) int {
	sequence, _ := ctx.Value(invocationKey{}).(int)
	return sequence
}

type proofRenewalKey struct{}

// WithProofRenewalBudget starts an apply's renewal budget. Derived contexts
// use the same budget across preparation, continuation, and scheduler workers.
func WithProofRenewalBudget(ctx context.Context) context.Context {
	return context.WithValue(ctx, proofRenewalKey{}, new(atomic.Uint32))
}

func reserveProofRenewal(ctx context.Context) (bool, error) {
	spent, ok := ctx.Value(proofRenewalKey{}).(*atomic.Uint32)
	if !ok {
		return false, defectError("a proof-window renewal runs under no apply renewal budget")
	}
	for {
		current := spent.Load()
		if current >= MaxProofRenewals {
			return false, nil
		}
		if spent.CompareAndSwap(current, current+1) {
			return true, nil
		}
	}
}

// AdmitApplyCapacity keeps the room every retained removal and resolution
// needs; no history count takes part.
func (s *Store) AdmitApplyCapacity(ctx context.Context, operation Operation, plan reconciliation.Plan, fresh bool) error {
	if !reconciliation.ValidContextOwnershipID(s.area.ContextOwnershipID()) {
		return defectError("apply admission has no matching context ownership identity")
	}
	if fresh {
		claimed, err := s.Claimed(ctx)
		if err != nil {
			return err
		}
		if err := admitOperations(len(claimed), plan); err != nil {
			return err
		}
		return s.admitWith(ctx, operation, plan, 0, 0, 0)
	}
	held, size, err := s.area.Usage(ctx)
	if err != nil {
		return err
	}
	pass, err := s.firstRemoval(ctx, operation, plan)
	if err != nil {
		return err
	}
	keptEntries, keptBytes := RemovalOperations*pass.entries, RemovalOperations*pass.bytes
	resolutions, err := s.resolutions(ctx, operation.ID, plan, "")
	if err != nil {
		return err
	}
	if held+keptEntries+resolutions*AttemptEntries > MaxEntries ||
		size+keptBytes+int64(resolutions)*AttemptBytes > MaxBytes {
		return refuseAtTheBound("the operation area keeps its remaining capacity for removal and resolution")
	}
	return nil
}
