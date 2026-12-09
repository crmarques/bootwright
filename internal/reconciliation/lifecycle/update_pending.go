package lifecycle

import (
	"context"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/custody"
)

type updateHolder struct {
	block   reconciliation.Block
	binding string
	effect  []string
	leaves  []string
}

type pendingLeaf struct {
	step, secret string
	leaf         bool
}

type updateBasis struct {
	current    string
	tip        string
	unfinished string
	holders    []updateHolder
	pending    []pendingLeaf
}

func declaredLeaves(capability Capability, block reconciliation.Block, effect []string) ([]string, error) {
	updater, updates := capability.(SecretLeafUpdater)
	if !updates {
		return nil, nil
	}
	leaves, err := updater.SecretLeaves(block)
	if err != nil {
		return nil, engineRequestDefect.Fail("the capability of block "+block.ID+" cannot name the Secrets it updates in place", "")
	}
	for _, leaf := range leaves {
		if !slices.Contains(effect, leaf) {
			return nil, engineRequestDefect.Fail("the capability of block "+block.ID+" declares Secret "+leaf+" a leaf it updates in place, which the block does not hold as effect material", "")
		}
	}
	return slices.Sorted(slices.Values(leaves)), nil
}

func (s Service) updateHolders(chain lineage) ([]updateHolder, error) {
	presents := chain.presenting()
	folded := chain.ownership()
	var holders []updateHolder
	for _, holding := range folded.Holdings() {
		if holding.Incarnation < 0 || folded.TakenBack(holding) || chain[holding.Holder].states.Of(holding.Block.ID) != reconciliation.BlockDone {
			continue
		}
		block := holding.Created
		capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		effect, classified, err := effectMaterialOf(capability, block)
		if err != nil {
			return nil, engineRequestDefect.Fail("the capability of block "+block.ID+" cannot name or classify the Secrets it holds, so no update of a held Secret is planned", "")
		}
		if !classified || len(effect) == 0 {
			continue
		}
		leaves, err := declaredLeaves(capability, block, effect)
		if err != nil {
			return nil, err
		}
		holders = append(holders, updateHolder{block: block, binding: presents.of(block.ID), effect: effect, leaves: leaves})
	}
	return holders, nil
}

func pendingOf(holders []updateHolder, pins custody.Pins) []pendingLeaf {
	var pending []pendingLeaf
	for _, holder := range holders {
		for _, secret := range holder.effect {
			pinned, held := pins.Pinned(holder.binding, secret)
			current, exists := pins.Current[secret]
			if !held || !exists || current.ID == pinned {
				continue
			}
			leaf := slices.Contains(holder.leaves, secret)
			if leaf || pins.Held(secret, pinned) {
				pending = append(pending, pendingLeaf{step: holder.block.ID, secret: secret, leaf: leaf})
			}
		}
	}
	return pending
}

func (s Service) readUpdateBasis(ctx context.Context, store recordReader) (updateBasis, error) {
	index, err := store.Index(ctx)
	if err != nil || index.Current == "" {
		return updateBasis{}, err
	}
	current, err := store.ReadOperation(ctx, index.Current)
	if err != nil || !operationstore.UpdatesRide(current) {
		return updateBasis{}, err
	}
	basis := updateBasis{current: current.ID, tip: index.Update}
	if basis.unfinished, err = operationstore.UnfinishedUpdate(ctx, store, index); err != nil {
		return updateBasis{}, err
	}
	plan, err := store.ReadPlan(ctx, current.ID)
	if err != nil {
		return updateBasis{}, err
	}
	states, err := store.BlockStates(ctx, current.ID, plan)
	if err != nil {
		return updateBasis{}, err
	}
	chain, err := ownedLineage(ctx, store, lineageMember{operation: current, plan: plan, states: states})
	if err != nil {
		return updateBasis{}, err
	}
	basis.holders, err = s.updateHolders(chain)
	return basis, err
}

func (b updateBasis) unleafed(contextName string) error {
	for _, pair := range b.pending {
		if !pair.leaf {
			return applyUpdateUnleafed.Fail("step "+pair.step+" holds Secret "+pair.secret+" at a version that is no longer current, and this build declares no way to place the current one in it, so nothing ran",
				"take back the step with "+contextCommand(contextName, "destroy")+", which releases the version it holds, then apply")
		}
	}
	return nil
}

func (b updateBasis) describe() string {
	var named []string
	for _, pair := range b.pending {
		named = append(named, "Secret "+pair.secret+" in step "+pair.step)
	}
	return strings.Join(named, ", ")
}
