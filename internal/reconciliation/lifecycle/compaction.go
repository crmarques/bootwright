package lifecycle

import (
	"context"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func (s engine) compact(ctx context.Context, tx Transaction, store OperationStore, decided operationPlan) (bool, error) {
	if decided.basis.operation == "" || holdsReservation(tx) || !readsAs(tx, reconciliation.PristineEvidence()) {
		return false, nil
	}
	for _, hold := range s.options.HistoryHolds {
		if holds, err := hold.HoldsHistory(ctx, tx); err != nil || holds {
			return false, nil
		}
	}
	current, err := readInventoryMember(ctx, store, decided.basis.operation)
	if err != nil || current.operation.Verb != reconciliation.Destroy ||
		current.operation.State != reconciliation.OperationDone || staged(current.operation) {
		return false, err
	}
	lineage, err := inventoryLineage(ctx, store, current)
	if err != nil || proveInventoryRecords(ctx, store, lineage) != nil {
		return false, nil
	}
	lingering, owns := lingeringOf(lineage.ownership())
	if owns {
		return false, nil
	}
	return store.Compact(ctx, operationstore.Compaction{Through: current.operation.ID, Lingering: lingering})
}

// trimHistoryReservations runs only over a verified compacted history with no
// remaining operation directories. A crash before this point keeps every
// reservation. A fresh apply can finish trimming after Reclaim removes residue.
func (s engine) trimHistoryReservations(ctx context.Context, tx Transaction, store OperationStore) {
	trim := s.options.TrimHistoryReservations
	if trim == nil || holdsReservation(tx) || !readsAs(tx, reconciliation.PristineEvidence()) {
		return
	}
	index, err := store.Index(ctx)
	if err != nil || index.Current != "" || index.Update != "" || index.Summary == "" {
		return
	}
	if _, found, err := store.Summary(ctx); err != nil || !found {
		return
	}
	claimed, err := store.Claimed(ctx)
	if err != nil || len(claimed) != 0 {
		return
	}
	for _, hold := range s.options.HistoryHolds {
		if holds, err := hold.HoldsHistory(ctx, tx); err != nil || holds {
			return
		}
	}
	// Keeping extra reservations is safe. Neither outcome changes the
	// material a later binding reopens, so this housekeeping refuses nothing.
	_ = trim(ctx, tx)
}

func lingeringOf(ownership reconciliation.Ownership) ([]operationstore.Lingering, bool) {
	if ownership.Err() != nil {
		return nil, true
	}
	lingering := []operationstore.Lingering{}
	for _, holding := range ownership.Holdings() {
		if holding.State != reconciliation.BlockDone {
			return nil, true
		}
		switch holding.Life {
		case reconciliation.LifeAbsent:
		case reconciliation.LifeRetained, reconciliation.LifeLeaving, reconciliation.LifeAbandoned:
			lingering = append(lingering, operationstore.Lingering{Block: holding.Block.ID, Kind: holding.Block.Kind, Object: holding.Block.Object, Life: holding.Life})
		default:
			return nil, true
		}
	}
	return lingering, false
}
