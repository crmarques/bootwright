package lifecycle

import (
	"cmp"
	"context"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type lineageMember struct {
	operation operationstore.Operation
	plan      reconciliation.Plan
	states    reconciliation.BlockStates
	effects   map[string]reconciliation.EffectState
	holds     map[string]bool
	takenBack []string
	whole     bool
	updates   []operationstore.LineageUpdate
}

type lineage []lineageMember

func readLineageMember(record operationstore.LineageMember) lineageMember {
	return lineageMember{operation: record.Operation, plan: record.Plan, takenBack: record.TakenBack}
}

func lineageOf(ctx context.Context, store recordReader, head lineageMember) (lineage, error) {
	members, err := operationstore.WalkLineage(ctx, store, head.operation, head.plan)
	if err != nil {
		return nil, err
	}
	chain := make(lineage, 0, len(members))
	for _, earlier := range members[:len(members)-1] {
		member := readLineageMember(earlier)
		if member.operation.Verb == reconciliation.Apply {
			member.states, err = store.BlockStates(ctx, member.operation.ID, member.plan)
			if err != nil {
				return nil, err
			}
		}
		chain = append(chain, member)
	}
	return withUpdates(ctx, store, append(chain, head))
}

func (l lineage) applies() lineage {
	return slices.DeleteFunc(slices.Clone(l), func(member lineageMember) bool { return member.operation.Verb != reconciliation.Apply })
}

func appliedLineage(ctx context.Context, store recordReader, operation operationstore.Operation) (lineage, error) {
	applied := operation
	if operation.Verb != reconciliation.Apply {
		if operation.Source == "" {
			return nil, nil
		}
		var err error
		if applied, err = store.ReadOperation(ctx, operation.Source); err != nil {
			return nil, err
		}
		if applied.Verb != reconciliation.Apply {
			return nil, notAnApply()
		}
	}
	plan, err := store.ReadPlan(ctx, applied.ID)
	if err != nil {
		return nil, err
	}
	return lineageOf(ctx, store, lineageMember{operation: applied, plan: plan})
}

func (l lineage) head() lineageMember { return l[len(l)-1] }

// restoredByHead returns the take-back already vetted during the lineage walk.
func (l lineage) restoredByHead() (lineageMember, bool) {
	if len(l) < 2 {
		return lineageMember{}, false
	}
	member := l[len(l)-2]
	return member, member.operation.ID == l.head().operation.Restores
}

func (l lineage) recordedHead(ctx context.Context, store recordReader) (lineage, error) {
	if len(l) == 0 || l.head().states != nil {
		return l, nil
	}
	head := l.head()
	states, err := store.BlockStates(ctx, head.operation.ID, head.plan)
	head.states = states
	return append(slices.Clone(l[:len(l)-1]), head), err
}

func (l lineage) members() []reconciliation.Member {
	members := make([]reconciliation.Member, 0, len(l))
	for _, member := range l {
		members = append(members, reconciliation.Member{
			Operation: member.operation.ID, Plan: member.plan, States: member.states, Effects: member.effects,
			Completed: member.operation.Verb == reconciliation.Apply && member.operation.State == reconciliation.OperationDone,
			TakenBack: member.takenBack, Whole: member.whole, Restores: member.operation.Restores,
		})
	}
	return members
}

func (l lineage) lostPendingRemoval(ctx context.Context, store decisionRecords, holding reconciliation.Holding, lostRecords map[int][]string) (bool, error) {
	for index := holding.Incarnation + 1; index <= holding.Holder; index++ {
		member := l[index]
		if member.operation.Verb != reconciliation.Destroy || member.states.Of(holding.Block.ID) != reconciliation.BlockPending {
			continue
		}
		lost, loaded := lostRecords[index]
		if !loaded {
			var err error
			lost, err = store.LostBlockRecords(ctx, member.operation.ID, member.plan)
			if err != nil {
				return false, err
			}
			lostRecords[index] = lost
		}
		if slices.Contains(lost, holding.Block.ID) {
			return true, nil
		}
	}
	return false, nil
}

func (l lineage) ownership() reconciliation.Ownership { return reconciliation.Fold(l.members()...) }

type owners struct {
	chain  lineage
	folded reconciliation.Ownership
}

func (l lineage) owners() owners { return owners{chain: l, folded: l.ownership()} }

func (o owners) of(block string) (lineageMember, reconciliation.Block, bool) {
	holding, held := o.folded.Holding(block)
	if !held || holding.Incarnation < 0 || o.folded.TakenBack(holding) {
		return lineageMember{}, reconciliation.Block{}, false
	}
	return o.chain[holding.Incarnation], holding.Created, true
}

func (o owners) routed(block string) (lineageMember, error) {
	switch len(o.chain) {
	case 0:
		return lineageMember{}, engineRecordsDamaged.Fail("the operation names no apply to route the block "+block+" to", "")
	case 1:
		return o.chain[0], nil
	}
	owner, _, held := o.of(block)
	if !held {
		return lineageMember{}, engineRecordsDamaged.Fail("no apply of the lineage of "+o.chain.head().operation.ID+" holds the block "+block, "")
	}
	return owner, nil
}

func (o owners) owned() []OwnedBlock {
	var held []OwnedBlock
	for _, holding := range o.folded.Holdings() {
		if holding.Incarnation >= 0 && !o.folded.TakenBack(holding) {
			held = append(held, OwnedBlock{Operation: o.chain[holding.Incarnation].operation.ID, Block: holding.Created})
		}
	}
	return held
}

func (o owners) incarnated() []reconciliation.Plan {
	plans := make([]reconciliation.Plan, len(o.chain))
	for _, holding := range o.folded.Holdings() {
		if holding.Incarnation >= 0 && !o.folded.TakenBack(holding) {
			plans[holding.Incarnation].Blocks = append(plans[holding.Incarnation].Blocks, holding.Created)
		}
	}
	return plans
}

func (o owners) definitions() []reconciliation.BlockDefinition {
	var all []reconciliation.BlockDefinition
	for _, held := range o.owned() {
		all = append(all, held.Block.BlockDefinition)
	}
	return all
}

func (o owners) lending(plan reconciliation.Plan) []reconciliation.BlockDefinition {
	return o.lendingBeside(plan, nil)
}

func (o owners) lendingBeside(plan reconciliation.Plan, taken []string) []reconciliation.BlockDefinition {
	definitions := planDefinitions(plan)
	for _, definition := range o.definitions() {
		if _, held := plan.Block(definition.ID); !held && !slices.Contains(taken, definition.ID) {
			definitions = append(definitions, definition)
		}
	}
	return definitions
}

func (o owners) removalLending(plan reconciliation.Plan, stage *operationstore.Stage) ([]reconciliation.BlockDefinition, map[string]bool) {
	removing := map[string]bool{}
	for _, block := range plan.Blocks {
		removing[block.ID] = true
	}
	if stage == nil {
		return planDefinitions(plan), removing
	}
	return o.lendingBeside(plan, stage.TakenBack), removing
}

func (l lineage) ownerOf(block string) (lineageMember, bool) {
	owner, _, held := l.owners().of(block)
	return owner, held
}

func (l lineage) removalPlan(started reconciliation.Plan) (reconciliation.Plan, error) {
	return reconciliation.Fold(append(l[:len(l)-1].members(), reconciliation.Member{Plan: started, Completed: true})...).CoveredPlan()
}

func (l lineage) ownedPlan() (reconciliation.Plan, error) { return l.ownership().CoveredPlan() }

func (l lineage) merged(added reconciliation.Plan) (reconciliation.Plan, error) {
	return reconciliation.LineageOf(append(l.members(), reconciliation.Member{Plan: added})...)
}

// record is a member's own record, never what the lineage holds.
func (m lineageMember) record() (reconciliation.Plan, reconciliation.BlockStates) {
	return m.plan, m.states
}

func (m lineageMember) unproved(abandoned map[string]bool) []string {
	return slices.DeleteFunc(unprovedBlocks(m.plan, m.states), func(id string) bool {
		return abandoned[id] || m.holds != nil && !m.holds[id]
	})
}

func (l lineage) plan() (reconciliation.Plan, error) {
	if len(l) == 1 {
		return l[0].plan, nil
	}
	return l.ownership().Plan()
}

func (l lineage) states() reconciliation.BlockStates {
	if len(l) == 1 {
		return l[0].states
	}
	held := reconciliation.BlockStates{}
	for _, holding := range l.ownership().Holdings() {
		if state, recorded := l[holding.Holder].states[holding.Block.ID]; recorded {
			held[holding.Block.ID] = state
		}
	}
	return held
}

func (l lineage) bindings() []string {
	var held []string
	for _, member := range l {
		held = joinBindings(held, member.operation.Bindings...)
		held = joinBindings(held, member.updateBindings()...)
	}
	return held
}

func (l lineage) definitions() []reconciliation.BlockDefinition { return l.owners().definitions() }

func (l lineage) routed(block string) (lineageMember, error) { return l.owners().routed(block) }

func (l lineage) ownerFor(block string) (string, error) {
	if len(l) == 0 {
		return "", nil
	}
	owner, err := l.routed(block)
	return owner.operation.ID, err
}

func lineageEntries(ctx context.Context, store recordReader, operation operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates) ([]LineageEntry, error) {
	if operation.Verb != reconciliation.Apply || operation.Predecessor == "" {
		return nil, nil
	}
	chain, err := lineageOf(ctx, store, lineageMember{operation: operation, plan: plan, states: states})
	if err != nil {
		return nil, err
	}
	entries := make([]LineageEntry, 0, len(chain))
	for _, member := range chain.applies() {
		entries = append(entries, LineageEntry{Operation: member.operation.ID, Verb: string(member.operation.Verb), State: string(member.observed())})
	}
	return entries, nil
}

func (l lineage) owned() []OwnedBlock { return l.owners().owned() }

func (l lineage) lending(plan reconciliation.Plan) []reconciliation.BlockDefinition {
	return l.owners().lending(plan)
}

func (l lineage) removalLending(plan reconciliation.Plan, stage *operationstore.Stage) ([]reconciliation.BlockDefinition, map[string]bool) {
	return l.owners().removalLending(plan, stage)
}

func ownerID(ctx context.Context, store recordReader, operation operationstore.Operation, block string) (string, error) {
	if operation.Verb == reconciliation.Apply {
		return ownerIn(ctx, store, operation, block)
	}
	if operation.Update != nil {
		over, err := store.ReadOperation(ctx, operation.Update.Over)
		if err != nil {
			return "", err
		}
		return ownerID(ctx, store, over, block)
	}
	if operation.Source == "" {
		return "", nil
	}
	applied, err := store.ReadOperation(ctx, operation.Source)
	if err != nil {
		return "", err
	}
	if applied.Verb != reconciliation.Apply {
		return "", notAnApply()
	}
	return ownerIn(ctx, store, applied, block)
}

func ownerIn(ctx context.Context, store recordReader, applied operationstore.Operation, block string) (string, error) {
	owner, err := routedIn(ctx, store, applied, block)
	return owner.ID, err
}

func routedIn(ctx context.Context, store recordReader, applied operationstore.Operation, block string) (operationstore.Operation, error) {
	if applied.Predecessor == "" {
		return applied, nil
	}
	chain, err := appliedLineage(ctx, store, applied)
	if err != nil {
		return operationstore.Operation{}, err
	}
	owner, err := chain.routed(block)
	return owner.operation, err
}

func predecessorLineage(ctx context.Context, store recordReader, operation operationstore.Operation) (lineage, error) {
	if operation.Verb != reconciliation.Apply || operation.Predecessor == "" {
		return nil, nil
	}
	return appliedLineage(ctx, store, operation)
}

func sourceLineage(ctx context.Context, store recordReader, source string) (lineage, error) {
	applied, err := store.ReadOperation(ctx, source)
	if err != nil {
		return nil, err
	}
	if applied.Verb != reconciliation.Apply {
		return nil, notAnApply()
	}
	return appliedLineage(ctx, store, applied)
}

func notAnApply() error {
	return engineRecordsDamaged.Fail("the operation this removal takes back is no apply", "")
}

func appliedView(ctx context.Context, store recordReader, applied operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates) (reconciliation.Plan, reconciliation.BlockStates, error) {
	if applied.Predecessor == "" {
		return plan, states, nil
	}
	chain, err := lineageOf(ctx, store, lineageMember{operation: applied, plan: plan, states: states})
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	merged, err := chain.plan()
	if err != nil {
		return reconciliation.Plan{}, nil, err
	}
	return merged, chain.states(), nil
}

func unfinishedOver(ctx context.Context, store recordReader, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates) ([]string, error) {
	if operation.Verb != reconciliation.Apply || operation.Predecessor == "" {
		return unfinishedBlocks(frozen, states), nil
	}
	chain, err := lineageOf(ctx, store, lineageMember{operation: operation, plan: frozen, states: states})
	if err != nil {
		return nil, err
	}
	unfinished := []string{}
	for _, holding := range chain.ownership().Unfinished() {
		unfinished = append(unfinished, holding.Block.ID+" ("+string(holding.State)+")")
	}
	return unfinished, nil
}

func lineageBindings(ctx context.Context, store recordReader, id string) ([]string, error) {
	head, err := store.ReadOperation(ctx, id)
	if err != nil {
		return nil, err
	}
	if head.Predecessor == "" {
		held, err := singleLineage(ctx, store, lineageMember{operation: head})
		if err != nil {
			return nil, err
		}
		return held[0].updateBindings(), nil
	}
	plan, err := store.ReadPlan(ctx, id)
	if err != nil {
		return nil, err
	}
	chain, err := lineageOf(ctx, store, lineageMember{operation: head, plan: plan})
	if err != nil {
		return nil, err
	}
	return chain.bindings(), nil
}

// ownedLineage is what the index operation's ownership folds: an apply's
// lineage, or a removal over the apply it removes, which also took back what
// its source covered and an earlier attempt removed from its own plan.
func ownedLineage(ctx context.Context, store recordReader, current lineageMember) (lineage, error) {
	switch operation := current.operation; {
	case operation.Verb == reconciliation.Apply && operation.Predecessor != "":
		held, err := lineageOf(ctx, store, current)
		if err != nil {
			return nil, err
		}
		_, err = held.plan()
		return held, err
	case operation.Verb == reconciliation.Destroy && operation.Source != "":
		return removalLineage(ctx, store, current)
	}
	return singleLineage(ctx, store, current)
}

// ReadInventory gives an abandonment preview of indexed ownership and compacted abandonments.
func ReadInventory(ctx context.Context, store OperationStore) ([]reconciliation.OwnedObject, error) {
	index, err := store.Index(ctx)
	if err != nil {
		return nil, err
	}
	if index.Current == "" && index.Summary == "" {
		return nil, engineRecordsDamaged.Fail("the index names no current operation for the retained ownership", "")
	}
	var inventory []reconciliation.OwnedObject
	if index.Current != "" {
		inventory, err = provedInventory(ctx, store, index.Current)
		if err != nil {
			return nil, err
		}
	}
	if index.Summary == "" {
		return inventory, nil
	}
	summary, _, err := store.Summary(ctx)
	if err != nil {
		return nil, err
	}
	return compactedAbandonments(inventory, summary.Lingering), nil
}

func provedInventory(ctx context.Context, store OperationStore, id string) ([]reconciliation.OwnedObject, error) {
	current, err := readInventoryMember(ctx, store, id)
	if err != nil {
		return nil, err
	}
	held, err := inventoryLineage(ctx, store, current)
	if err != nil {
		return nil, err
	}
	if err := proveInventoryRecords(ctx, store, held); err != nil {
		return nil, err
	}
	return inventoryFromLineage(held)
}

func compactedAbandonments(inventory []reconciliation.OwnedObject, lingering []operationstore.Lingering) []reconciliation.OwnedObject {
	positions := make(map[[2]string]int, len(inventory))
	for i, object := range inventory {
		positions[[2]string{object.Kind, object.Object}] = i
	}
	for _, holding := range lingering {
		if holding.Life != reconciliation.LifeAbandoned || holding.Kind == "" || holding.Object == "" {
			continue
		}
		key := [2]string{holding.Kind, holding.Object}
		position, found := positions[key]
		if !found {
			position = len(inventory)
			positions[key] = position
			inventory = append(inventory, reconciliation.OwnedObject{
				Kind: holding.Kind, Object: holding.Object, Operation: holding.Operation,
				State: reconciliation.BlockDone, Verb: reconciliation.Destroy, Life: holding.Life,
			})
		}
		object := &inventory[position]
		if !slices.Contains(object.Abandoned, holding.Block) {
			object.Abandoned = append(object.Abandoned, holding.Block)
		}
		if !slices.Contains(object.Blocks, holding.Block) {
			object.Blocks = append(object.Blocks, holding.Block)
		}
	}
	slices.SortFunc(inventory, func(a, b reconciliation.OwnedObject) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Object, b.Object))
	})
	return inventory
}

func proveInventoryRecords(ctx context.Context, store OperationStore, held lineage) error {
	for _, member := range held {
		if member.operation.State == reconciliation.OperationDone && pendingRemains(member.plan, member.states) {
			return engineRecordsDamaged.Fail("a completed operation in the owned inventory has unfinished step records", "")
		}
		lost, err := store.LostBlockRecords(ctx, member.operation.ID, member.plan)
		if err != nil {
			return err
		}
		if len(lost) != 0 {
			return engineRecordsDamaged.Fail("an operation in the owned inventory has attempts without step records", "")
		}
	}
	return nil
}

func (m lineageMember) doneWithPendingSteps() bool {
	return m.operation.State == reconciliation.OperationDone && pendingRemains(m.plan, m.states)
}

func (m lineageMember) standingView() Standing {
	held := standingOf(m.operation, m.plan, m.states)
	return Standing{
		Held: held.held, Verb: held.verb, State: held.state,
		Source: m.operation.Source, Staged: staged(m.operation),
		ExplicitPreparation: m.plan.Preparation != nil && m.plan.Preparation.Command != string(reconciliation.Apply),
	}
}

// Read the original removal plan when a replacement carries the take-back.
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

func indexedInventoryMember(ctx context.Context, store OperationStore) (lineageMember, error) {
	index, err := store.Index(ctx)
	if err != nil || index.Current == "" {
		return lineageMember{}, err
	}
	return readInventoryMember(ctx, store, index.Current)
}

func readInventoryMember(ctx context.Context, store OperationStore, id string) (lineageMember, error) {
	operation, err := store.ReadOperation(ctx, id)
	if err != nil {
		return lineageMember{}, err
	}
	plan, err := store.ReadPlan(ctx, operation.ID)
	if err != nil {
		return lineageMember{}, err
	}
	states, err := store.BlockStates(ctx, operation.ID, plan)
	if err != nil {
		return lineageMember{}, err
	}
	return lineageMember{operation: operation, plan: plan, states: states}, nil
}

func ownedInventory(ctx context.Context, store recordReader, current lineageMember) ([]reconciliation.OwnedObject, error) {
	held, err := inventoryLineage(ctx, store, current)
	if err != nil {
		return nil, err
	}
	return inventoryFromLineage(held)
}

func inventoryLineage(ctx context.Context, store recordReader, current lineageMember) (lineage, error) {
	if current.operation.Verb == reconciliation.Destroy && current.operation.Source == "" {
		effects, err := settledEffects(ctx, store, current.operation.ID, current.plan, current.states)
		if err != nil {
			return nil, err
		}
		current.effects = effects
	}
	return ownedLineage(ctx, store, current)
}

func inventoryFromLineage(held lineage) ([]reconciliation.OwnedObject, error) {
	inventory := held.ownership().Inventory()
	if inventory == nil {
		return nil, engineRecordsDamaged.Fail("the current operation's recorded ownership cannot be folded", "")
	}
	return inventory, nil
}

// removalLineage folds the removed apply lineage, the removals it replaces by
// `replaces`, oldest first, and itself.
func removalLineage(ctx context.Context, store recordReader, current lineageMember) (lineage, error) {
	held, err := statedLineage(ctx, store, current.operation.Source)
	if err != nil {
		return nil, err
	}
	if len(held) > 1 {
		if _, err := held.plan(); err != nil {
			return nil, err
		}
	}
	var covered []string
	for _, holding := range held.ownership().Covered() {
		covered = append(covered, holding.Block.ID)
	}
	removals, err := replacedChain(ctx, store, current.operation)
	if err != nil {
		return nil, err
	}
	removals = append(removals, current)
	for index := range removals {
		member := &removals[index]
		if member.states == nil {
			if member.states, err = store.BlockStates(ctx, member.operation.ID, member.plan); err != nil {
				return nil, err
			}
		}
		if member.effects, err = settledEffects(ctx, store, member.operation.ID, member.plan, member.states); err != nil {
			return nil, err
		}
		member.whole = member.operation.Stage == nil
		took := covered
		if !member.whole {
			took = member.operation.Stage.TakenBack
		}
		for _, id := range took {
			if _, removing := member.plan.Block(id); !removing {
				member.takenBack = append(member.takenBack, id)
			}
		}
	}
	return withUpdates(ctx, store, append(held, removals...))
}

func statedLineage(ctx context.Context, store recordReader, source string) (lineage, error) {
	applied, err := store.ReadOperation(ctx, source)
	if err != nil {
		return nil, err
	}
	if applied.Verb != reconciliation.Apply {
		return nil, notAnApply()
	}
	plan, err := store.ReadPlan(ctx, applied.ID)
	if err != nil {
		return nil, err
	}
	states, err := store.BlockStates(ctx, applied.ID, plan)
	if err != nil {
		return nil, err
	}
	return lineageOf(ctx, store, lineageMember{operation: applied, plan: plan, states: states})
}

func removalAttempts(ctx context.Context, store recordReader, operation operationstore.Operation, plan *reconciliation.Plan, block string, through int) ([]RemovalAttempt, error) {
	if operation.Verb != reconciliation.Destroy {
		return nil, nil
	}
	members, err := replacedChain(ctx, store, operation)
	if err != nil {
		return nil, err
	}
	if plan == nil {
		read, err := store.ReadPlan(ctx, operation.ID)
		if err != nil {
			return nil, err
		}
		plan = &read
	}
	members = append(members, lineageMember{operation: operation, plan: *plan})
	var attempts []RemovalAttempt
	for index, member := range members {
		frozen, found := member.plan.Block(block)
		if !found || RecordedNoAction(frozen) || frozen.Relaxation == EraseRetain {
			continue
		}
		record, err := store.Block(ctx, member.operation.ID, block)
		if err != nil {
			return nil, err
		}
		last := record.Attempts
		if index == len(members)-1 && through >= 0 {
			last = min(last, through)
		}
		for number := 1; number <= last; number++ {
			settled, err := settledAttempt(ctx, store, member.operation.ID, block, number)
			if err != nil {
				return nil, err
			}
			if settled.Effect == reconciliation.EffectNoEffect {
				continue
			}
			attempted, err := store.Attempt(ctx, member.operation.ID, block, number)
			if err != nil {
				return nil, err
			}
			attempt := RemovalAttempt{Prepared: len(attempted.Preparation) != 0}
			if attempted.Failure != nil {
				attempt.Code = attempted.Failure.Code
			}
			attempts = append(attempts, attempt)
		}
	}
	return attempts, nil
}

func replacedChain(ctx context.Context, store recordReader, operation operationstore.Operation) (lineage, error) {
	members, err := operationstore.WalkReplaced(ctx, store, operation)
	if err != nil {
		return nil, err
	}
	var chain lineage
	for index := len(members) - 1; index >= 0; index-- {
		chain = append(chain, readLineageMember(members[index]))
	}
	return chain, nil
}

func (l lineage) frozenPlans() []reconciliation.Plan {
	plans := make([]reconciliation.Plan, 0, len(l))
	for _, member := range l {
		plans = append(plans, member.plan)
	}
	return plans
}

func (l lineage) kept() map[string]bool {
	kept := map[string]bool{}
	for _, holding := range l.ownership().Holdings() {
		if l[holding.Holder].operation.Verb == reconciliation.Apply && holding.Incarnation >= 0 {
			kept[holding.Block.ID] = true
		}
	}
	return kept
}

func (l lineage) live() ([]string, reconciliation.BlockStates) {
	var live []string
	states := reconciliation.BlockStates{}
	folded := l.ownership()
	for _, holding := range folded.Covered() {
		if holding.Incarnation >= 0 && !folded.TakenBack(holding) {
			live = append(live, holding.Block.ID)
			states[holding.Block.ID] = holding.State
		}
	}
	return live, states
}

func (l lineage) unstarted() []string {
	folded := l.ownership()
	covered := map[string]bool{}
	for _, holding := range folded.Covered() {
		covered[holding.Block.ID] = true
	}
	var ids []string
	for _, holding := range folded.Holdings() {
		if holding.Incarnation >= 0 && !folded.TakenBack(holding) && !covered[holding.Block.ID] {
			ids = append(ids, holding.Block.ID)
		}
	}
	return ids
}

func (l lineage) remaining(frozen reconciliation.Plan) reconciliation.Plan {
	folded, last := l.ownership(), len(l)-1
	remaining := reconciliation.Ordered(frozen, func(block reconciliation.Block) bool {
		holding, held := folded.Holding(block.ID)
		return held && holding.Holder == last && (holding.State != reconciliation.BlockDone || holding.Life == reconciliation.LifeLeaving)
	})
	remaining.Preparation = nil
	return remaining
}

func (l lineage) current(holding reconciliation.Holding) bool {
	member := l[holding.Holder]
	if member.operation.Verb == reconciliation.Apply {
		return true
	}
	_, own := member.plan.Block(holding.Block.ID)
	return own && holding.Holder == len(l)-1
}

func settledEffects(ctx context.Context, store recordReader, operation string, plan reconciliation.Plan, states reconciliation.BlockStates) (map[string]reconciliation.EffectState, error) {
	effects := map[string]reconciliation.EffectState{}
	for _, block := range plan.Blocks {
		if state := states.Of(block.ID); state != reconciliation.BlockDone && state != reconciliation.BlockFailed {
			continue
		}
		record, err := store.Block(ctx, operation, block.ID)
		if err != nil {
			return nil, err
		}
		if record.Attempts < 1 {
			continue
		}
		settled, resolved, err := store.LastResolution(ctx, operation, block.ID, record.Attempts)
		if err != nil {
			return nil, err
		}
		if !resolved || settled.Effect == "" {
			if settled, err = store.Attempt(ctx, operation, block.ID, record.Attempts); err != nil {
				return nil, err
			}
		}
		effects[block.ID] = settled.Effect
	}
	return effects, nil
}

// coveredBy is what a removal of an operation takes back, and so what every view
// of its ownership reports: a completed apply's whole plan, an incomplete
// apply's started blocks, or a removal's blocks not yet proved gone.
func coveredBy(operation operationstore.Operation, plan reconciliation.Plan, states reconciliation.BlockStates) reconciliation.Plan {
	covered := reconciliation.Plan{Verb: plan.Verb, Blocks: []reconciliation.Block{}, Preparation: plan.Preparation}
	for _, holding := range (lineage{{operation: operation, plan: plan, states: states}}).ownership().Covered() {
		covered.Blocks = append(covered.Blocks, holding.Block)
	}
	return covered
}

func (m lineageMember) observed() reconciliation.OperationState {
	return observedState(m.operation, m.plan, m.states)
}
