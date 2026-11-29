package lifecycle

import (
	"context"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

type History struct {
	Current, Selected string
	Operations        []HistoryOperation
	Selections        contexts.SelectionHistory
}

type HistoryOperation struct {
	ID, Revision     string
	Verb             reconciliation.Verb
	State            reconciliation.OperationState
	Blocks           []HistoryBlock
	Created, Updated string
}

type HistoryBlock struct {
	ID       string
	State    reconciliation.BlockState
	Attempts []operationstore.HistoryAttempt
}

type historyReader struct {
	store   OperationStore
	context string
	visits  map[string]reconciliation.Verb
	open    map[string]bool
	result  *History
	entries int
}

func (s Service) history(ctx context.Context, identity ContextIdentity, selections contexts.SelectionHistory, area operationstore.Area) (*History, error) {
	store := s.options.Operations(area, nil)
	index, err := store.Index(ctx)
	if err != nil {
		return nil, err
	}
	history := &History{Current: index.Current, Selected: identity.Revision, Operations: []HistoryOperation{}, Selections: selections}
	reader := historyReader{store: store, context: identity.Name, result: history,
		visits: map[string]reconciliation.Verb{}, open: map[string]bool{}}
	if err := reader.visit(ctx, index.Current, ""); err != nil {
		return nil, err
	}
	latest, err := store.Index(ctx)
	if err != nil {
		return nil, err
	}
	if latest != index {
		return nil, operationstore.HistoryMoved()
	}
	return history, nil
}

func (r *historyReader) visit(ctx context.Context, id string, verb reconciliation.Verb) error {
	if id == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.open[id] {
		return damagedHistory("a cycle links the recorded operations")
	}
	if prior, found := r.visits[id]; found {
		if verb != "" && prior != verb {
			return damagedHistory("a link names an operation of the wrong kind")
		}
		return nil
	}
	if len(r.visits) >= operationstore.MaxOperations {
		return damagedHistory("the linked history exceeds the operation limit")
	}
	operation, err := r.store.ReadOperation(ctx, id)
	if err != nil {
		return err
	}
	if operation.Context != r.context || (verb != "" && operation.Verb != verb) {
		return damagedHistory("a link names an operation of the wrong context or kind")
	}
	r.visits[id], r.open[id] = operation.Verb, true
	sourceVerb := reconciliation.Apply
	if operation.Verb == reconciliation.Apply {
		sourceVerb = ""
	}
	for _, link := range []struct {
		id   string
		verb reconciliation.Verb
	}{
		{operation.Predecessor, reconciliation.Apply},
		{operation.Restores, reconciliation.Destroy},
		{operation.Source, sourceVerb},
		{operation.Replaces, reconciliation.Destroy},
	} {
		if err := r.visit(ctx, link.id, link.verb); err != nil {
			return err
		}
	}
	delete(r.open, id)
	return r.appendOperation(ctx, operation)
}

func (r *historyReader) appendOperation(ctx context.Context, operation operationstore.Operation) error {
	plan, err := r.store.ReadPlan(ctx, operation.ID)
	if err != nil {
		return err
	}
	digest, err := plan.Digest()
	if err != nil {
		return err
	}
	if plan.Verb != operation.Verb || digest != operation.PlanDigest {
		return damagedHistory("an operation contradicts its frozen plan")
	}
	entry := HistoryOperation{ID: operation.ID, Revision: operation.Revision, Verb: operation.Verb,
		State: operation.State, Created: operation.Created, Updated: operation.Updated, Blocks: []HistoryBlock{}}
	for _, block := range plan.Blocks {
		history, err := r.store.AttemptHistory(ctx, operation.ID, block.ID)
		if err != nil {
			return err
		}
		r.entries += 1 + len(history.Attempts)
		if r.entries > operationstore.MaxEntries {
			return damagedHistory("the linked history exceeds the operation area entry limit")
		}
		entry.Blocks = append(entry.Blocks, HistoryBlock{ID: block.ID, State: history.State, Attempts: history.Attempts})
	}
	r.result.Operations = append(r.result.Operations, entry)
	return nil
}

func damagedHistory(reason string) error {
	return engineRecordsDamaged.Fail("lifecycle history cannot be read because "+reason, "restore the context store")
}
