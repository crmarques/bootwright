package lifecycle

import (
	"context"
	"maps"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func withUpdates(ctx context.Context, store recordReader, chain lineage) (lineage, error) {
	index, err := store.Index(ctx)
	if err != nil || index.Update == "" {
		return chain, err
	}
	over, err := operationstore.WalkUpdates(ctx, store, index.Update)
	if err != nil {
		return nil, err
	}
	for position := range chain {
		chain[position].updates = over[chain[position].operation.ID]
	}
	return chain, nil
}

func refuseUnfinishedUpdate(ctx context.Context, store recordReader, contextName, what string) error {
	index, err := store.Index(ctx)
	if err != nil {
		return err
	}
	unfinished, err := operationstore.UnfinishedUpdate(ctx, store, index)
	if err != nil || unfinished == "" {
		return err
	}
	return engineUpdateUnfinished.Fail("the update "+unfinished+", which places a held Secret's new version, is unfinished, so "+what+" starts before it is done",
		"run "+contextCommand(contextName, "apply")+", which finishes the update first, then repeat the command")
}

func singleLineage(ctx context.Context, store recordReader, member lineageMember) (lineage, error) {
	return withUpdates(ctx, store, lineage{member})
}

func (p presenting) moved(updates []operationstore.LineageUpdate) presenting {
	for _, update := range updates {
		for _, move := range update.Operation.Update.Moves {
			if update.States.Of(move.Step) != reconciliation.BlockDone || p.of(move.Step) != move.From {
				continue
			}
			p = presenting{lineage: p.lineage, steps: maps.Clone(p.steps)}
			if p.steps == nil {
				p.steps = map[string]string{}
			}
			p.steps[move.Step] = move.To
		}
	}
	return p
}

func (m lineageMember) updateBindings() []string {
	var issued []string
	for _, update := range m.updates {
		issued = joinBindings(issued, update.Operation.Bindings...)
	}
	return issued
}

func (l lineage) moves() map[string][]string {
	issued := map[string][]string{}
	for _, member := range l {
		for _, update := range member.updates {
			for _, move := range update.Operation.Update.Moves {
				issued[move.Step] = joinBindings(issued[move.Step], move.To)
			}
		}
	}
	return issued
}
