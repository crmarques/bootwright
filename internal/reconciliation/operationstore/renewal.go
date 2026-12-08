package operationstore

import (
	"context"
	"path"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const MaxProofRenewals = 2

func (s *Store) RenewProofWindow(ctx context.Context, id, dependent string, number int, proofs []string) (bool, error) {
	if len(proofs) == 0 || !slices.IsSorted(proofs) || len(slices.Compact(slices.Clone(proofs))) != len(proofs) || slices.Contains(proofs, dependent) {
		return false, defectError("a proof-window renewal names no ordered set of proofs apart from its dependent")
	}
	name, err := reconciliation.FormatNumber(number)
	if err != nil {
		return false, err
	}
	target := path.Join(id, "blocks", dependent, "attempt-"+name+".json")
	data, found, err := s.area.Read(ctx, target, MaxAttemptBytes)
	if err != nil {
		return false, err
	}
	var record Attempt
	if !found {
		return false, recordError("the lifecycle attempt record is missing its durable start")
	}
	if err := s.decodeIn(ctx, id, data, MaxAttemptBytes, &record); err != nil {
		return false, err
	}
	if record.Phase != "running" || record.Block != dependent || record.Number != number || record.Resolution != 0 {
		return false, recordError("the lifecycle attempt record contradicts its renewal")
	}
	for _, proof := range proofs {
		current, err := s.readBlock(ctx, id, proof)
		if err != nil {
			return false, err
		}
		if current.State != reconciliation.BlockDone {
			return false, defectError("a proof-window renewal names a proof that is not done")
		}
	}
	counted, err := s.countRenewal(ctx)
	if err != nil || !counted {
		return false, err
	}
	updated, err := s.now()
	if err != nil {
		return false, err
	}
	outcome, effect, _ := reconciliation.RenewalTransition()
	record.Phase, record.Outcome, record.Effect, record.Updated, record.Renewed = "observed", outcome, effect, updated, slices.Clone(proofs)
	if err := validateAttempt(record); err != nil {
		return false, err
	}
	encoded, err := encode(record, MaxAttemptBytes)
	if err != nil {
		return false, err
	}
	if err := s.area.Replace(ctx, target, encoded, data); err != nil {
		return false, err
	}
	_, _, err = s.finishRenewal(ctx, id, dependent, proofs)
	return err == nil, err
}

func (s *Store) finishRenewal(ctx context.Context, id, dependent string, proofs []string) (reconciliation.BlockState, bool, error) {
	_, _, state := reconciliation.RenewalTransition()
	for _, block := range append(slices.Clone(proofs), dependent) {
		current, err := s.readBlock(ctx, id, block)
		if err != nil {
			return "", false, err
		}
		if current.State == state {
			continue
		}
		current.State = state
		if err := s.publishBlock(ctx, id, current); err != nil {
			return "", false, err
		}
	}
	return state, true, nil
}

func (s *Store) countRenewal(ctx context.Context) (bool, error) {
	s.ledger.Lock()
	defer s.ledger.Unlock()
	sequence := applyInvocationFrom(ctx)
	history, expected, err := s.readInvocations(ctx)
	if err != nil {
		return false, err
	}
	if sequence < 1 || sequence > len(history.Receipts) || history.Receipts[sequence-1].Outcome != InvocationOpen {
		return false, defectError("a proof-window renewal runs under no open apply invocation")
	}
	receipt := &history.Receipts[sequence-1]
	if receipt.Renewals >= MaxProofRenewals {
		return false, nil
	}
	receipt.Renewals++
	data, err := encode(history, MaxInvocationHistoryBytes)
	if err != nil || len(data) != len(expected) {
		return false, defectError("a proof-window renewal must fit its admitted receipt")
	}
	return true, s.area.Replace(ctx, ApplyInvocationRecordPath, data, expected)
}

func validRenewal(record Attempt) bool {
	if len(record.Renewed) == 0 {
		return true
	}
	outcome, effect, _ := reconciliation.RenewalTransition()
	return record.Phase == "observed" && record.Resolution == 0 && record.Outcome == outcome && record.Effect == effect &&
		len(record.Renewed) <= reconciliation.MaxBlocks && slices.IsSorted(record.Renewed) &&
		len(slices.Compact(slices.Clone(record.Renewed))) == len(record.Renewed) &&
		!slices.Contains(record.Renewed, record.Block) &&
		!slices.ContainsFunc(record.Renewed, func(id string) bool { return !reconciliation.ValidSegment(id) })
}
