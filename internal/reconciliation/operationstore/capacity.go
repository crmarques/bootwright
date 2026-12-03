package operationstore

import (
	"context"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type Capacity struct {
	InvocationReceipts int
	InvocationBytes    int
	Operations         int
	Entries            int
	Bytes              int64
}

func (s *Store) CapacityUsage(ctx context.Context) (Capacity, error) {
	history, ledger, err := s.readInvocations(ctx)
	if err != nil {
		return Capacity{}, err
	}
	claimed, err := s.Claimed(ctx)
	if err != nil {
		return Capacity{}, err
	}
	entries, size, err := s.area.Usage(ctx)
	if err != nil {
		return Capacity{}, err
	}
	return Capacity{InvocationReceipts: len(history.Receipts), InvocationBytes: len(ledger),
		Operations: len(claimed), Entries: entries, Bytes: size}, nil
}

func (s *Store) RoomFor(ctx context.Context, verb reconciliation.Verb) (bool, error) {
	plan := reconciliation.Plan{Verb: verb}
	claimed, err := s.Claimed(ctx)
	if err != nil {
		return false, err
	}
	err = admitOperations(len(claimed), plan)
	if err == nil {
		err = s.admit(ctx, "", plan, "", "", 0)
	}
	if AtTheBound(err) {
		return false, nil
	}
	return err == nil, err
}
