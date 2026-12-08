package lifecycle

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

// capture publishes an apply's outputs through the transaction before it records the block done.
// It discards outputs from other transitions, clears material on every path, and logs only the
// diagnosis on failure.
func (s Service) capture(ctx context.Context, tx Transaction, boundary *logBoundary, log *operationstore.Log, verb reconciliation.Verb, block reconciliation.Block, state reconciliation.BlockState, produced []Produced) error {
	defer ClearProduced(produced)
	if len(produced) == 0 || verb != reconciliation.Apply || state != reconciliation.BlockDone {
		return nil
	}
	err := s.publishProduced(ctx, tx, block, produced, false)
	for _, reported := range diagnostics.Of(err) {
		_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "custody-failed", Block: block.ID, Detail: reported.Code + ": " + reported.Message})
	}
	return err
}

func (s Service) publishProduced(ctx context.Context, tx Transaction, producer reconciliation.Block, produced []Produced, unproved bool) error {
	block := producer.ID
	var declared []string
	if !unproved {
		outputs, err := s.declaredOutputs(producer)
		if err != nil {
			return err
		}
		declared = outputNames(outputs)
	}
	outputs := make([]secretstore.ProducedInput, 0, len(produced))
	names := make(map[string]bool, len(produced))
	for _, output := range produced {
		if !reconciliation.ValidSegment(output.Name) || names[output.Name] {
			return engineProducedNameInvalid.Fail("a block offered produced material under an invalid or repeated name", "")
		}
		if !unproved && (!slices.Contains(declared, output.Name) || output.Identity == "") {
			return engineProducedNameInvalid.Fail("the block "+block+" offered the produced output "+output.Name+", which it does not declare or presents with no identity", "")
		}
		names[output.Name] = true
		identity := output.Identity
		if unproved {
			identity = ""
		}
		outputs = append(outputs, secretstore.ProducedInput{Name: output.Name, Material: output.Material, Unproved: unproved, Identity: identity})
	}
	return tx.Secrets(ctx, func(selected secretstore.Context, area secretstore.Area) error {
		if !unproved {
			if err := s.sameProducer(ctx, selected, area, producer, produced); err != nil {
				return err
			}
		}
		_, err := s.binder.Produce(ctx, selected, area, custody.ProduceRequest{Block: block, Outputs: outputs})
		return err
	})
}

func (s Service) sameProducer(ctx context.Context, selected secretstore.Context, area secretstore.Area, producer reconciliation.Block, produced []Produced) error {
	for _, output := range produced {
		held, exists, err := s.binder.ReadProducedInArea(ctx, selected, area, producer.ID, output.Name)
		held.Material.Clear()
		if err != nil {
			return err
		}
		if exists && !held.Unproved && held.Identity != output.Identity {
			return engineRecaptureMismatch.Fail(
				"the "+output.Name+" block "+producer.ID+" recaptured presents another identity ("+output.Identity+") than the one custody holds ("+held.Identity+"), so it does not replace it",
				"find what replaced the effect "+producer.ID+" proved; this context's records name the original")
		}
	}
	return nil
}

// keepBeforeRemoval publishes a copy a removal would delete, marked unproved, when custody holds
// no entry for it (D124). A crash leaves the copy in its old location, in custody, or in both.
// A failed publication stops removal. A removal with no copy to keep proceeds.
func (s Service) keepBeforeRemoval(ctx context.Context, tx Transaction, boundary *logBoundary, log *operationstore.Log, capability Capability, execution Execution) error {
	keeper, ok := capability.(Keeper)
	if !ok {
		return nil
	}
	entry, keeps, err := keeper.Keeps(execution.Block)
	if err != nil || !keeps {
		return err
	}
	block := execution.Block.ID
	held := false
	err = tx.Secrets(ctx, func(selected secretstore.Context, area secretstore.Area) error {
		var err error
		held, err = s.binder.Holds(ctx, selected, area, entry.Block, entry.Name)
		return err
	})
	if err == nil && !held {
		var published bool
		published, err = s.keep(ctx, tx, keeper, entry, execution)
		if err == nil && published {
			_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "kept-unproved", Block: block, Detail: entry.Block + "/" + entry.Name})
		}
	}
	for _, reported := range diagnostics.Of(err) {
		_ = boundary.append(ctx, log, operationstore.LogRecord{Event: "custody-failed", Block: block, Detail: reported.Code + ": " + reported.Message})
	}
	return err
}

// keep publishes the one copy entry names, unproved, under the block that
// captures it once proved, and reports whether it published one. A copy no
// longer found publishes nothing; one that cannot be read whole refuses.
func (s Service) keep(ctx context.Context, tx Transaction, keeper Keeper, entry KeptEntry, execution Execution) (bool, error) {
	execution.ReadOnly = true
	copied, err := keeper.Keep(ctx, execution)
	produced := copied.Produced
	defer ClearProduced(produced)
	if err != nil {
		return false, err
	}
	switch copied.State {
	case KeptAbsent:
		return false, nil
	case KeptUnofferable:
		return false, destroyKeepUnreadable.Fail(
			"the copy of "+entry.Block+"/"+entry.Name+" at "+copied.Path+" cannot be read whole ("+copied.Reason+"), so the removal that would delete it did not run",
			"inspect "+copied.Path+"; to keep the access, replace it with a regular file holding this cluster's kubeconfig within its bound; to accept losing it, move it aside; then repeat the destroy")
	case KeptOffered:
	default:
		return false, engineProducedNameInvalid.Fail("the removal step "+execution.Block.ID+" reported a kept copy outside the closed states", "")
	}
	var kept []Produced
	for _, output := range produced {
		if output.Name == entry.Name && len(kept) == 0 {
			kept = append(kept, output)
		}
	}
	if len(kept) == 0 {
		return false, nil
	}
	if err := s.publishProduced(ctx, tx, reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: entry.Block}}, kept, true); err != nil {
		return false, err
	}
	return true, nil
}

// capturedAttempt preserves the run outcome if custody holds its output, records cancelation when
// the invocation was canceled, and records unknown after failed publication. Marking that last case
// failed could let destroy remove the only copy of a proved effect. Unknown makes either verb
// resolve it and recapture first.
func (s Service) capturedAttempt(ctx context.Context, tx Transaction, boundary *logBoundary, log *operationstore.Log, verb reconciliation.Verb, block reconciliation.Block, outcome reconciliation.Outcome, produced []Produced, runErr error) (reconciliation.Outcome, error) {
	_, state, err := reconciliation.AttemptTransition(outcome)
	if err != nil {
		ClearProduced(produced)
		return outcome, runErr
	}
	if err := s.capture(ctx, tx, boundary, log, verb, block, state, produced); err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return reconciliation.OutcomeCanceled, err
		}
		return reconciliation.OutcomeUnknown, err
	}
	return outcome, runErr
}

// withdrawFrozen withdraws exactly the entries a completed removal froze
// (state-reconciliation.md "Custody follows its effect").
func (s Service) withdrawFrozen(ctx context.Context, tx Transaction, plan reconciliation.Plan, takenBack, carried []string) error {
	whole := takenBack == nil
	frozen := frozenCustody(plan, takenBack)
	return tx.Secrets(ctx, func(selected secretstore.Context, area secretstore.Area) error {
		held, err := s.binder.HeldProducedInArea(ctx, selected, area)
		if err != nil {
			return err
		}
		var blocks, unfrozen []string
		for _, entry := range held {
			key := entry.Block + "/" + entry.Name
			_, planned := plan.Block(entry.Block)
			switch {
			case !whole && !slices.Contains(takenBack, entry.Block):
			case !whole && !planned && !slices.Contains(carried, key):
				unfrozen = append(unfrozen, key)
			case !whole && !planned && !slices.Contains(blocks, entry.Block):
				blocks = append(blocks, entry.Block)
			case !whole && !planned:
			case !slices.Contains(frozen, key):
				unfrozen = append(unfrozen, key)
			case !slices.Contains(blocks, entry.Block):
				blocks = append(blocks, entry.Block)
			}
		}
		if len(unfrozen) != 0 {
			return custodyLeftover(unfrozen)
		}
		if len(blocks) != 0 {
			if _, err := s.binder.WithdrawBlocks(ctx, selected, area, blocks); err != nil {
				return err
			}
		}
		if !whole {
			return nil
		}
		left, err := s.binder.HeldProducedInArea(ctx, selected, area)
		if err != nil || len(left) == 0 {
			return err
		}
		var named []string
		for _, entry := range left {
			named = append(named, entry.Block+"/"+entry.Name)
		}
		return custodyLeftover(named)
	})
}

func frozenCustody(plan reconciliation.Plan, takenBack []string) []string {
	frozen := slices.Clone(plan.Withdraws)
	for _, block := range plan.Blocks {
		if block.Inverse == nil || takenBack != nil && !slices.Contains(takenBack, block.ID) {
			continue
		}
		for _, effect := range block.Inverse.Effects {
			if entry, custodied := reconciliation.CustodyEntryOf(effect); custodied {
				frozen = append(frozen, entry)
			}
		}
	}
	return frozen
}

func custodyLeftover(entries []string) error {
	slices.Sort(entries)
	return engineRecordsDamaged.Fail(
		"custody holds "+strings.Join(slices.Compact(entries), ", ")+", which the completed removal did not freeze, so it withdraws nothing",
		"export what is still needed, then delete the context with bootwright context delete --purge")
}
