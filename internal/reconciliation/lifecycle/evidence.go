package lifecycle

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// BlockEvidence carries durable facts decoded only by the evidence-owning capability.
type BlockEvidence struct {
	Operation string
	Attempts  int
	// Block is the frozen block with its request and digest, carrying
	// references, never Secret material, for owner validation.
	Block          reconciliation.Block
	Kind           string
	Object         string
	Implementation string
	Verb           reconciliation.Verb
	State          reconciliation.BlockState
	Evidence       json.RawMessage
	FailureCodes   []string
	CarriedRemoval bool
	// Prepared says an attempt recorded a preparation, which an installer writes before any effect on a node.
	Prepared bool
}

// Evidence reads current-operation facts without probing or writing. A missing
// record cannot prove what was realized.
func (s Service) Evidence(ctx context.Context, contextName, kind, object string) ([]BlockEvidence, error) {
	return s.objectEvidence(ctx, contextName, kind, object, evidenceOwners, false)
}

// MachinePowerEvidence includes completed take-backs to expose previous removal to a pending replacement.
func (s Service) MachinePowerEvidence(ctx context.Context, contextName, object string) ([]BlockEvidence, error) {
	return s.objectEvidence(ctx, contextName, "Machine", object, evidenceOwners, true)
}

// EvidenceForObjects resolves the current lineage once for the named objects,
// without reading Secret material or observing live effects.
func (s Service) EvidenceForObjects(ctx context.Context, contextName, kind string, objects []string) (map[string][]BlockEvidence, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	name, err := s.resolve(ctx, contextName)
	if err != nil {
		return nil, err
	}
	records := make(map[string][]BlockEvidence, len(objects))
	for _, object := range objects {
		records[object] = nil
	}
	err = s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		return s.evidenceAt(ctx, view, kind, records, evidenceOwners, false)
	})
	if err != nil {
		return nil, err
	}
	return records, nil
}

// AppliedEvidence reads the original apply lineage while a removal is current.
func (s Service) AppliedEvidence(ctx context.Context, contextName, kind, object string) ([]BlockEvidence, error) {
	return s.objectEvidence(ctx, contextName, kind, object, appliedOwners, false)
}

// HeldApplyEvidence reads the apply proof for the current incarnation of
// steps whose effects the current lineage still holds. An installed host key
// may belong to a step already taken back while the Machine itself remains.
func (s Service) HeldApplyEvidence(ctx context.Context, contextName, kind, object, implementation string) ([]BlockEvidence, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	if kind == "" || object == "" || implementation == "" {
		return nil, engineRequestDefect.Fail("a held apply evidence read needs an exact binding and object", "")
	}
	name, err := s.resolve(ctx, contextName)
	if err != nil {
		return nil, err
	}
	var found []BlockEvidence
	err = s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		// A shared root hold excludes new mutations. An existing writer can still hold the context lease.
		if err := checkMutationLease(ctx, view); err != nil {
			return err
		}
		store := s.store(view)
		current, err := indexedInventoryMember(ctx, store)
		if err != nil || current.operation.ID == "" {
			return err
		}
		held, err := inventoryLineage(ctx, store, current)
		if err != nil {
			return err
		}
		if err := proveInventoryRecords(ctx, store, held); err != nil {
			return err
		}
		fold := held.ownership()
		inventory := fold.Inventory()
		if inventory == nil {
			return engineRecordsDamaged.Fail("the current operation's recorded ownership cannot be folded", "")
		}
		at := slices.IndexFunc(inventory, func(row reconciliation.OwnedObject) bool {
			return row.Kind == kind && row.Object == object
		})
		if at < 0 {
			return nil
		}
		row := inventory[at]
		whole := machine.OwnershipState{
			Verb: string(row.Verb), State: string(row.State), Life: string(row.Life), MixedOwnership: row.MixedOwnership,
		}
		if !whole.Held() {
			return nil
		}
		holdings := fold.Holdings()
		for _, holding := range holdings {
			block := holding.Created
			if block.Kind == kind && block.Object == object && held[holding.Holder].operation.Verb == reconciliation.Destroy {
				switch holding.Life {
				case reconciliation.LifeAbsent:
					if fold.TakenBack(holding) {
						return nil
					}
				case reconciliation.LifeRetained, reconciliation.LifeLeaving, reconciliation.LifeAbandoned:
					return nil
				}
			}
		}
		for _, holding := range holdings {
			block := holding.Created
			if holding.Incarnation < 0 || block.Kind != kind || block.Object != object || block.Implementation != implementation {
				continue
			}
			state := machine.OwnershipState{
				Verb: string(held[holding.Holder].operation.Verb), State: string(holding.State), Life: string(holding.Life),
			}
			if !state.Held() {
				continue
			}
			owner := held[holding.Incarnation].operation
			if err := s.proveContracts(reconciliation.Plan{Blocks: []reconciliation.Block{block}}, owner.Contracts); err != nil {
				return err
			}
			proof, err := blockEvidence(ctx, store, owner.ID, block, owner.Verb)
			if err != nil {
				return err
			}
			proof.Block = block
			found = append(found, proof)
		}
		return checkMutationLease(ctx, view)
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

type ownersOf func(context.Context, recordReader, lineageMember) ([]lineageMember, error)

func (s Service) objectEvidence(ctx context.Context, contextName, kind, object string, owners ownersOf, carried bool) ([]BlockEvidence, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	if kind == "" || object == "" {
		return nil, engineRequestDefect.Fail("an evidence read names no object", "")
	}
	name, err := s.resolve(ctx, contextName)
	if err != nil {
		return nil, err
	}
	found := map[string][]BlockEvidence{object: nil}
	err = s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		return s.evidenceAt(ctx, view, kind, found, owners, carried)
	})
	if err != nil {
		return nil, err
	}
	return found[object], nil
}

func (s Service) objectEvidenceAt(ctx context.Context, view View, kind, object string, owners ownersOf) ([]BlockEvidence, error) {
	found := map[string][]BlockEvidence{object: nil}
	if err := s.evidenceAt(ctx, view, kind, found, owners, false); err != nil {
		return nil, err
	}
	return found[object], nil
}

func (s Service) evidenceAt(ctx context.Context, view View, kind string, found map[string][]BlockEvidence, owners ownersOf, carried bool) error {
	if _, emptyObject := found[""]; kind == "" || emptyObject {
		return engineRequestDefect.Fail("an evidence read names no object", "")
	}
	store := s.store(view)
	index, err := store.Index(ctx)
	if err != nil || index.Current == "" {
		return err
	}
	operation, err := store.ReadOperation(ctx, index.Current)
	if err != nil {
		return err
	}
	plan, err := store.ReadPlan(ctx, operation.ID)
	if err != nil {
		return err
	}
	held, err := owners(ctx, store, lineageMember{operation: operation, plan: plan})
	if err != nil {
		return err
	}
	line := lineage(held)
	ownership := line.ownership()
	if carried && ownership.Err() != nil {
		return engineRecordsDamaged.Fail("the current operation's recorded ownership cannot be folded", "")
	}
	for _, holding := range ownership.Holdings() {
		owner, block := held[holding.Holder], holding.Block
		records, selected := found[block.Object]
		if block.Kind != kind || !selected {
			continue
		}
		if !line.current(holding) {
			if carried && holding.Incarnation >= 0 && ownership.TakenBack(holding) && s.DeletingMachineRealizer(block.Implementation) {
				frozen := reconciliation.Plan{Blocks: []reconciliation.Block{block}}
				if err := s.proveContracts(frozen, line.hostFactContracts(holding)); err != nil {
					return err
				}
				found[block.Object] = append(records, BlockEvidence{
					Operation: owner.operation.ID, Block: block, Kind: kind, Object: block.Object, Implementation: block.Implementation,
					Verb: reconciliation.Destroy, State: reconciliation.BlockDone, CarriedRemoval: true,
				})
			}
			continue
		}
		if err := s.proveContracts(reconciliation.Plan{Blocks: []reconciliation.Block{block}}, owner.operation.Contracts); err != nil {
			return err
		}
		evidence, err := blockEvidence(ctx, store, owner.operation.ID, block, owner.operation.Verb)
		if err != nil {
			return err
		}
		evidence.Block = block
		found[block.Object] = append(records, evidence)
	}
	return nil
}

func evidenceOwners(ctx context.Context, store recordReader, current lineageMember) ([]lineageMember, error) {
	switch {
	case current.operation.Verb == reconciliation.Destroy && current.operation.Source != "":
		return removalLineage(ctx, store, current)
	case current.operation.Verb != reconciliation.Apply || current.operation.Predecessor == "":
		return []lineageMember{current}, nil
	}
	return lineageOf(ctx, store, current)
}

func appliedOwners(ctx context.Context, store recordReader, current lineageMember) ([]lineageMember, error) {
	if current.operation.Verb == reconciliation.Apply {
		return evidenceOwners(ctx, store, current)
	}
	return sourceLineage(ctx, store, current.operation.Source)
}

type EvidenceLookup struct {
	Dependency   func(reconciliation.Block) (BlockEvidence, error)
	Prerequisite func(id string) (BlockEvidence, error)
}

// ProvedEvidence is Execution.Proved of an apply: direct dependencies in plan order, then prerequisites.
func ProvedEvidence(verb reconciliation.Verb, plan reconciliation.Plan, block reconciliation.Block, lookup EvidenceLookup) ([]BlockEvidence, error) {
	if verb != reconciliation.Apply {
		return nil, nil
	}
	var proved []BlockEvidence
	for _, dependency := range plan.Blocks {
		if !slices.Contains(block.Dependencies, dependency.ID) {
			continue
		}
		evidence, err := lookup.Dependency(dependency)
		if err != nil {
			return nil, err
		}
		proved = append(proved, evidence)
	}
	for _, id := range block.Prerequisites {
		evidence, err := lookup.Prerequisite(id)
		if err != nil {
			return nil, err
		}
		proved = append(proved, evidence)
	}
	return proved, nil
}

func provedDependencies(ctx context.Context, store OperationStore, operation operationstore.Operation, plan reconciliation.Plan, block reconciliation.Block) ([]BlockEvidence, error) {
	var owned owners
	var held bool
	return ProvedEvidence(operation.Verb, plan, block, EvidenceLookup{
		Dependency: func(dependency reconciliation.Block) (BlockEvidence, error) {
			return blockEvidence(ctx, store, operation.ID, dependency, operation.Verb)
		},
		Prerequisite: func(id string) (BlockEvidence, error) {
			if !held {
				chain, err := lineageOf(ctx, store, lineageMember{operation: operation, plan: plan})
				if err != nil {
					return BlockEvidence{}, err
				}
				owned, held = chain.owners(), true
			}
			owner, prerequisite, found := owned.of(id)
			if !found {
				return BlockEvidence{}, applyPrerequisiteLost.Fail("no apply of the lineage of "+operation.ID+" holds the prerequisite "+id, "")
			}
			return blockEvidence(ctx, store, owner.operation.ID, prerequisite, operation.Verb)
		},
	})
}

// ApplyEvidence is Execution.ApplyProved: the whole dependency chain in the original plan's order.
func ApplyEvidence(plan reconciliation.Plan, blockID string, lookup func(reconciliation.Block) (BlockEvidence, error)) ([]BlockEvidence, error) {
	index := slices.IndexFunc(plan.Blocks, func(block reconciliation.Block) bool { return block.ID == blockID })
	if index < 0 {
		return nil, engineRecordsDamaged.Fail("the original apply has no dependency identity for this block", "")
	}
	dependencies := map[string]bool{}
	pending := slices.Clone(plan.Blocks[index].Dependencies)
	for len(pending) != 0 {
		id := pending[0]
		pending = pending[1:]
		if dependencies[id] {
			continue
		}
		dependencies[id] = true
		dependency := slices.IndexFunc(plan.Blocks, func(block reconciliation.Block) bool { return block.ID == id })
		if dependency < 0 {
			return nil, engineRecordsDamaged.Fail("the original apply names a missing dependency", "")
		}
		pending = append(pending, plan.Blocks[dependency].Dependencies...)
	}
	var proved []BlockEvidence
	for _, dependency := range plan.Blocks {
		if !dependencies[dependency.ID] {
			continue
		}
		evidence, err := lookup(dependency)
		if err != nil {
			return nil, err
		}
		proved = append(proved, evidence)
	}
	return proved, nil
}

// applyDependencies uses the held transaction's store, never re-entering
// Workspace: removal may hold its exclusive lock while needing apply facts.
func (s Service) applyDependencies(ctx context.Context, store recordReader, applyOperation, blockID string) ([]BlockEvidence, error) {
	operation, err := store.ReadOperation(ctx, applyOperation)
	if err != nil {
		return nil, err
	}
	if operation.Verb != reconciliation.Apply {
		return nil, engineRequestDefect.Fail("dependency identity must come from the original apply", "")
	}
	plan, err := store.ReadPlan(ctx, applyOperation)
	if err != nil {
		return nil, err
	}
	held := lineage{{operation: operation, plan: plan}}
	if operation.Predecessor != "" {
		if held, err = lineageOf(ctx, store, held[0]); err != nil {
			return nil, err
		}
		if plan, err = held.plan(); err != nil {
			return nil, err
		}
	}
	owned := held.owners()
	return ApplyEvidence(plan, blockID, func(dependency reconciliation.Block) (BlockEvidence, error) {
		owner, frozen, _ := owned.of(dependency.ID)
		if err := s.proveContracts(reconciliation.Plan{Blocks: []reconciliation.Block{dependency}}, owner.operation.Contracts); err != nil {
			return BlockEvidence{}, err
		}
		evidence, err := blockEvidence(ctx, store, owner.operation.ID, dependency, reconciliation.Apply)
		if err != nil {
			return BlockEvidence{}, err
		}
		evidence.Block = frozen
		evidence.Evidence = slices.Clone(evidence.Evidence)
		return evidence, nil
	})
}

func (s Service) applyRecords(ctx context.Context, store recordReader, applyOperation, blockID string) ([]BlockEvidence, []json.RawMessage, error) {
	proved, err := s.applyDependencies(ctx, store, applyOperation, blockID)
	if err != nil {
		return nil, nil, err
	}
	preparations, err := applyPreparations(ctx, store, applyOperation, blockID)
	return proved, preparations, err
}

func applyPreparations(ctx context.Context, store recordReader, applyOperation, blockID string) ([]json.RawMessage, error) {
	operation, err := store.ReadOperation(ctx, applyOperation)
	if err != nil {
		return nil, err
	}
	if operation.Verb != reconciliation.Apply {
		return nil, engineRequestDefect.Fail("dependency identity must come from the original apply", "")
	}
	record, err := store.Block(ctx, applyOperation, blockID)
	if err != nil {
		return nil, err
	}
	var preparations []json.RawMessage
	for number := 1; number <= record.Attempts; number++ {
		attempt, err := store.Attempt(ctx, applyOperation, blockID, number)
		if err != nil {
			return nil, err
		}
		if len(attempt.Preparation) != 0 {
			preparations = append(preparations, slices.Clone(attempt.Preparation))
		}
	}
	return preparations, nil
}

func clonedPreparations(preparations []json.RawMessage) []json.RawMessage {
	var cloned []json.RawMessage
	for _, preparation := range preparations {
		cloned = append(cloned, slices.Clone(preparation))
	}
	return cloned
}

// blockEvidence reads the latest attempt's last resolution, or the attempt
// itself. Unstarted or running records carry no evidence from earlier records.
func blockEvidence(ctx context.Context, store recordReader, operation string, block reconciliation.Block, verb reconciliation.Verb) (BlockEvidence, error) {
	evidence := BlockEvidence{
		Operation: operation, Kind: block.Kind, Object: block.Object, Implementation: block.Implementation,
		Verb: verb, State: reconciliation.BlockPending,
	}
	record, err := store.Block(ctx, operation, block.ID)
	if err != nil {
		return BlockEvidence{}, err
	}
	evidence.State = record.State
	evidence.Attempts = record.Attempts
	if record.Attempts < 1 {
		return evidence, nil
	}
	var settled operationstore.Attempt
	for number := 1; number <= record.Attempts; number++ {
		if settled, err = settledAttempt(ctx, store, operation, block.ID, number); err != nil {
			return BlockEvidence{}, err
		}
		attempt, err := store.Attempt(ctx, operation, block.ID, number)
		if err != nil {
			return BlockEvidence{}, err
		}
		evidence.Prepared = evidence.Prepared || len(attempt.Preparation) != 0
		code := ""
		if settled.Failure != nil {
			code = settled.Failure.Code
		}
		evidence.FailureCodes = append(evidence.FailureCodes, code)
	}
	if settled.Phase == "observed" {
		evidence.Evidence = settled.Evidence
		if verb == reconciliation.Apply && record.State == reconciliation.BlockDone {
			evidence.Evidence, err = resetEvidence(ctx, store, operation, block.ID, settled.Evidence)
		}
	}
	return evidence, err
}

// handsOn is false for a resolution left unknown: its evidence only explains its block.
func handsOn(record operationstore.Attempt) bool {
	return record.Phase == "observed" && (record.Resolution == 0 || record.Effect != reconciliation.EffectUnknown)
}

func settledPreviousEvidence(ctx context.Context, store recordReader, operation, block string) (json.RawMessage, error) {
	record, err := store.Block(ctx, operation, block)
	if err != nil || record.Attempts < 1 {
		return nil, err
	}
	settled, err := settledAttempt(ctx, store, operation, block, record.Attempts)
	if err != nil || !handsOn(settled) {
		return nil, err
	}
	return resetEvidence(ctx, store, operation, block, settled.Evidence)
}

func resetEvidence(ctx context.Context, store recordReader, operation, block string, evidence json.RawMessage) (json.RawMessage, error) {
	if len(evidence) == 0 || string(evidence) == "null" {
		return evidence, nil
	}
	resets, err := store.RootResets(ctx, operation, block)
	if err != nil || len(resets) == 0 {
		return evidence, err
	}
	return slices.Clone(resets[len(resets)-1].Evidence), nil
}

func settledAttempt(ctx context.Context, store recordReader, operation, block string, number int) (operationstore.Attempt, error) {
	attempt, err := store.Attempt(ctx, operation, block, number)
	if err != nil {
		return operationstore.Attempt{}, err
	}
	resolution, resolved, err := store.LastResolution(ctx, operation, block, number)
	if err != nil || !resolved {
		return attempt, err
	}
	return resolution, nil
}
