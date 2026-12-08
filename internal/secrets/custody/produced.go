package custody

import (
	"context"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

// Produce keeps what one block's proved effect produced, through the area the
// lifecycle transaction lends. It takes no lock of its own, because that
// transaction already holds the store's.
func (s Service) Produce(ctx context.Context, selected secretstore.Context, area secretstore.Area, request ProduceRequest) ([]secretstore.Produced, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.access == nil {
		return nil, secretstore.Failure("store.implementation", "secret service is not configured")
	}
	var result []secretstore.Produced
	err := s.access.MutateArea(ctx, selected, area, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return diagnostics.NewFailureWithRemediation("secret.store.uninitialized",
				"produced material needs an initialized secret store, and the secret store of context "+selected.Name+" is not initialized", "",
				secrets.Command(selected.Name, "encryption init"))
		}
		var err error
		result, err = session.Produce(ctx, request.Block, request.Outputs)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s Service) WithdrawBlocks(ctx context.Context, selected secretstore.Context, area secretstore.Area, blocks []string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if s.access == nil {
		return false, secretstore.Failure("store.implementation", "secret service is not configured")
	}
	withdrawn := false
	err := s.access.MutateArea(ctx, selected, area, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return nil
		}
		var err error
		withdrawn, err = session.WithdrawBlocks(ctx, blocks)
		return err
	})
	return withdrawn, err
}

func (s Service) DiscardProduced(ctx context.Context, selected secretstore.Context, area secretstore.Area, block, name string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if s.access == nil {
		return false, secretstore.Failure("store.implementation", "secret service is not configured")
	}
	discarded := false
	err := s.access.MutateArea(ctx, selected, area, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return nil
		}
		var err error
		discarded, err = session.Discard(ctx, block, name)
		return err
	})
	return discarded, err
}

// Holds reports, through the lent area, whether custody holds the produced
// entry of block and name, proved or not. A store never initialized holds
// none. It reads the entry's material only to prove the entry readable, and
// clears it at once.
func (s Service) Holds(ctx context.Context, selected secretstore.Context, area secretstore.Area, block, name string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if s.access == nil {
		return false, secretstore.Failure("store.implementation", "secret service is not configured")
	}
	held := false
	err := s.access.MutateArea(ctx, selected, area, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return nil
		}
		read, found, err := session.ReadProduced(ctx, block, name)
		read.Material.Clear()
		held = found
		return err
	})
	return held, err
}

// ReadProduced reads one produced entry under the store's shared lock. An
// entry that does not exist, including in a store never initialized, reports
// false and no material; an entry kept unproved says so.
func (s Service) ReadProduced(ctx context.Context, request ReadProducedRequest) (secretstore.ProducedMaterial, bool, error) {
	if err := ctx.Err(); err != nil {
		return secretstore.ProducedMaterial{}, false, err
	}
	if s.access == nil {
		return secretstore.ProducedMaterial{}, false, secretstore.Failure("store.implementation", "secret service is not configured")
	}
	selected, err := s.access.Context(ctx, request.ContextName)
	if err != nil {
		return secretstore.ProducedMaterial{}, false, err
	}
	var read secretstore.ProducedMaterial
	found := false
	err = s.access.View(ctx, selected.Context, true, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return nil
		}
		var err error
		read, found, err = session.ReadProduced(ctx, request.Block, request.Name)
		return err
	})
	if err != nil {
		read.Material.Clear()
		return secretstore.ProducedMaterial{}, false, err
	}
	return read, found, nil
}

func (s Service) ReadProducedInArea(ctx context.Context, selected secretstore.Context, area secretstore.Area, block, name string) (secretstore.ProducedMaterial, bool, error) {
	if err := ctx.Err(); err != nil {
		return secretstore.ProducedMaterial{}, false, err
	}
	if s.access == nil {
		return secretstore.ProducedMaterial{}, false, secretstore.Failure("store.implementation", "secret service is not configured")
	}
	var result secretstore.ProducedMaterial
	var found bool
	err := s.access.MutateArea(ctx, selected, area, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return nil
		}
		var err error
		result, found, err = session.ReadProduced(ctx, block, name)
		return err
	})
	if err != nil {
		result.Material.Clear()
		return secretstore.ProducedMaterial{}, false, err
	}
	return result, found, nil
}

// ProducedAvailable inspects custody metadata without unlocking or reading
// credential bytes. ReadProduced remains the authority for a later export.
func (s Service) ProducedAvailable(ctx context.Context, request ReadProducedRequest) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if s.access == nil {
		return false, secretstore.Failure("store.implementation", "secret service is not configured")
	}
	selected, err := s.access.Context(ctx, request.ContextName)
	if err != nil {
		return false, err
	}
	found := false
	err = s.access.View(ctx, selected.Context, false, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return nil
		}
		snapshot, err := session.Inspect(ctx)
		if err != nil {
			return err
		}
		for _, entry := range snapshot.Produced {
			if entry.Block == request.Block && entry.Name == request.Name && !entry.Unproved {
				found = true
			}
		}
		return nil
	})
	return found, err
}

// HeldProduced names every produced entry custody holds for a context, from
// metadata alone: it neither unlocks the store nor reads material.
func (s Service) HeldProduced(ctx context.Context, request ReadProducedRequest) ([]secretstore.Produced, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.access == nil {
		return nil, secretstore.Failure("store.implementation", "secret service is not configured")
	}
	selected, err := s.access.Context(ctx, request.ContextName)
	if err != nil {
		return nil, err
	}
	var held []secretstore.Produced
	err = s.access.View(ctx, selected.Context, false, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return nil
		}
		snapshot, err := session.Inspect(ctx)
		held = snapshot.Produced
		return err
	})
	return held, err
}

// HeldProducedInArea names, through the lent area, every produced entry
// custody holds, from metadata alone.
func (s Service) HeldProducedInArea(ctx context.Context, selected secretstore.Context, area secretstore.Area) ([]secretstore.Produced, error) {
	snapshot, err := s.inspectLentArea(ctx, selected, area)
	return snapshot.Produced, err
}

// HoldsHistoryInArea checks the bindings and outputs that pin operation history.
func (s Service) HoldsHistoryInArea(ctx context.Context, selected secretstore.Context, area secretstore.Area) (bool, error) {
	snapshot, err := s.inspectLentArea(ctx, selected, area)
	return len(snapshot.Bindings) != 0 || len(snapshot.Produced) != 0, err
}

func (s Service) inspectLentArea(ctx context.Context, selected secretstore.Context, area secretstore.Area) (secretstore.Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return secretstore.Snapshot{}, err
	}
	if s.access == nil {
		return secretstore.Snapshot{}, secretstore.Failure("store.implementation", "secret service is not configured")
	}
	var snapshot secretstore.Snapshot
	err := s.access.MutateArea(ctx, selected, area, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return nil
		}
		var err error
		snapshot, err = session.Inspect(ctx)
		return err
	})
	return snapshot, err
}
