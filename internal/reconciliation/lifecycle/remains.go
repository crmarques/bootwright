package lifecycle

import (
	"context"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type Remains = reconciliation.Remains

func remainsOf(ctx context.Context, store recordReader, decided operationPlan) (reconciliation.Remains, error) {
	if decided.verb != reconciliation.Destroy {
		return nil, nil
	}
	head, current := operationstore.Operation{Source: decided.source}, []reconciliation.Plan{decided.plan}
	switch {
	case !decided.fresh && decided.operation.Verb == reconciliation.Destroy:
		head, current = operationstore.Operation{Replaces: decided.operation.ID, Source: decided.operation.Source}, nil
	case decided.basis.record.Verb == reconciliation.Destroy && decided.basis.operation != "" && decided.basis.operation != decided.source:
		head.Replaces = decided.basis.operation
	}
	chain, err := replacedChain(ctx, store, head)
	if err != nil {
		return nil, err
	}
	return reconciliation.RemainsKeeping(decided.keptSteps(), append(chain.frozenPlans(), current...)...), nil
}

func (s engine) remainsIn(ctx context.Context, name string, decided operationPlan) (reconciliation.Remains, error) {
	if decided.verb != reconciliation.Destroy {
		return nil, nil
	}
	var remains reconciliation.Remains
	err := s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		var err error
		remains, err = remainsOf(ctx, s.store(view), decided)
		return err
	})
	return remains, err
}

func doneRemains(ctx context.Context, store recordReader, decided operationPlan, final *OperationResult, terminal error) error {
	if terminal != nil || final == nil || decided.verb != reconciliation.Destroy || final.Receipt.State != string(reconciliation.OperationDone) {
		return terminal
	}
	var err error
	final.Remains, err = remainsOf(ctx, store, decided)
	return err
}

func LastRemains(ctx context.Context, store OperationStore) (reconciliation.Remains, error) {
	index, err := store.Index(ctx)
	if err != nil || index.Current == "" {
		return nil, err
	}
	operation, err := store.ReadOperation(ctx, index.Current)
	if err != nil || operation.Verb != reconciliation.Destroy || operation.State != reconciliation.OperationDone {
		return nil, err
	}
	decided := operationPlan{verb: reconciliation.Destroy, operation: operation}
	if staged(operation) && operation.Source != "" {
		plan, err := store.ReadPlan(ctx, operation.ID)
		if err != nil {
			return nil, err
		}
		folded, err := removalLineage(ctx, store, lineageMember{operation: operation, plan: plan})
		if err != nil {
			return nil, err
		}
		decided.keptBlocks = folded.keptBlocks()
	}
	return remainsOf(ctx, store, decided)
}
