package lifecycle

import (
	"context"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// Standing projects the durable operation another command would meet at entry.
type Standing struct {
	Held                bool
	Verb                reconciliation.Verb
	State               reconciliation.OperationState
	Source              string
	Staged              bool
	ExplicitPreparation bool
}

// Standing reads the engine decision state under the shared workspace lock.
// It issues no probes to hosts and changes no records.
func (s Service) Standing(ctx context.Context, contextName string) (Standing, error) {
	if err := s.available(ctx); err != nil {
		return Standing{}, err
	}
	name, err := s.resolve(ctx, contextName)
	if err != nil {
		return Standing{}, err
	}
	var projected Standing
	err = s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		if err := checkMutationLease(ctx, view); err != nil {
			return err
		}
		store := s.store(view)
		current, err := indexedInventoryMember(ctx, store)
		if err != nil {
			return err
		}
		if current.operation.ID == "" {
			return refuseUnindexed(ctx, view, store)
		}
		held := standingOf(current.operation, current.plan, current.states)
		projected = Standing{
			Held: held.held, Verb: held.verb, State: held.state,
			Source: current.operation.Source, Staged: staged(current.operation),
			ExplicitPreparation: current.plan.Preparation != nil && current.plan.Preparation.Command != string(reconciliation.Apply),
		}
		return nil
	})
	if err != nil {
		return Standing{}, err
	}
	return projected, nil
}
