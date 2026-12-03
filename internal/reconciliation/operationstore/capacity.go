package operationstore

import "context"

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
