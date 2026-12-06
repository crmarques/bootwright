package lifecycle

import (
	"context"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

// MachineProgress reads host links from the current ownership lineage without
// probing or reopening a revision.
func (s Service) MachineProgress(ctx context.Context, contextName string) (map[string][]machine.HeldBlock, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	name, err := s.resolve(ctx, contextName)
	if err != nil {
		return nil, err
	}
	var progress map[string][]machine.HeldBlock
	err = s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		store := s.store(view)
		current, err := indexedInventoryMember(ctx, store)
		if err != nil {
			return err
		}
		if current.operation.ID == "" {
			contradictions, err := unindexed(ctx, view, store)
			if err == nil && len(contradictions) != 0 {
				err = engineRecordsDamaged.Fail("the operation index does not account for the recorded operations", "")
			}
			return err
		}
		if current.operation.State == reconciliation.OperationDone && pendingRemains(current.plan, current.states) {
			return engineRecordsDamaged.Fail("the completed operation has unfinished step records", "")
		}
		held, err := inventoryLineage(ctx, store, current)
		if err != nil {
			return err
		}
		progress, err = s.machineProgress(held, held.ownership())
		return err
	})
	return progress, err
}

func (s Service) machineProgress(held lineage, ownership reconciliation.Ownership) (map[string][]machine.HeldBlock, error) {
	if ownership.Err() != nil {
		return nil, engineRecordsDamaged.Fail("the current operation's recorded ownership cannot be folded", "")
	}
	progress := map[string][]machine.HeldBlock{}
	var unreadableFacts error
	for _, holding := range ownership.Holdings() {
		block := holding.Block
		if block.Kind == "" || block.Object == "" {
			continue
		}
		bound, offered := s.capabilities.Resolve(block.Kind, block.Implementation)
		var links []HostLink
		contracts := held.hostFactContracts(holding)
		supported := offered && bound != nil && s.proveContracts(reconciliation.Plan{Blocks: []reconciliation.Block{block}}, contracts) == nil
		if supported {
			facts, err := bound.Facts(block)
			if err == nil {
				links = facts.Hosts
			} else {
				supported = false
				if unreadableFacts == nil {
					unreadableFacts = unreadable(block, held[holding.Holder].operation.Executable, err)
				}
			}
		}
		if !supported && block.Kind == string(api.Machine) {
			links = []HostLink{{Machine: block.Object, Relation: Realizes}}
		}
		for _, link := range links {
			progress[link.Machine] = append(progress[link.Machine], machine.HeldBlock{
				ID: block.ID, Relation: link.Relation,
				OwnershipState: machine.OwnershipState{
					Verb: string(held[holding.Holder].operation.Verb), State: string(holding.State), Life: string(holding.Life),
				},
			})
		}
	}
	return progress, unreadableFacts
}

// A carried take-back can name the preceding removal as its holder without
// having a step in that plan. Find the plan that actually froze its request.
func (l lineage) hostFactContracts(holding reconciliation.Holding) map[string]string {
	if l[holding.Holder].operation.Verb == reconciliation.Apply {
		return l[holding.Holder].operation.Contracts
	}
	block := holding.Block
	for i := holding.Holder; i >= 0; i-- {
		if frozen, found := l[i].plan.Block(block.ID); found &&
			frozen.Kind == block.Kind && frozen.Object == block.Object && frozen.Implementation == block.Implementation &&
			frozen.ContentDigest == block.ContentDigest && frozen.RequestDigest == block.RequestDigest {
			return l[i].operation.Contracts
		}
	}
	return nil
}

// DeletingMachineRealizer describes this build's binding, before power reads
// the recorded realization and proves the actual target.
func (s Service) DeletingMachineRealizer(implementation string) bool {
	if s.capabilities == nil {
		return false
	}
	bound, ok := s.capabilities.Resolve(string(api.Machine), implementation)
	if !ok || bound == nil {
		return false
	}
	contract := bound.Contract()
	return contract.Role == capability.RealizesMachine && contract.Has(capability.Deletion)
}
