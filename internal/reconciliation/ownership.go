package reconciliation

import (
	"cmp"
	"slices"
)

type Life string

const (
	LifeAbsent       Life = "absent"
	LifeRealizing    Life = "realizing"
	LifeRealized     Life = "realized"
	LifeUnproved     Life = "unproved"
	LifeRemoving     Life = "removing"
	LifeLeaving      Life = "leaving"
	LifeRetained     Life = "retained"
	LifeAbandoned    Life = "abandoned"
	LifePartial      Life = "partial"
	LifeInconclusive Life = "inconclusive"
	LifeNoEffect     Life = "no-effect"
)

func LifeAfter(prior Life, verb Verb, state BlockState, effect EffectState, inverse *Inverse) Life {
	switch {
	case state == BlockPending:
		return prior
	case state == BlockRunning && verb == Apply:
		return LifeRealizing
	case state == BlockRunning:
		return LifeRemoving
	case state == BlockDone && verb == Apply:
		return LifeRealized
	case state == BlockFailed && verb == Destroy && effect == EffectPartial:
		return LifePartial
	case state == BlockFailed && verb == Destroy && effect == EffectInconclusive:
		return LifeInconclusive
	case state == BlockFailed && verb == Destroy && effect == EffectNoEffect:
		return LifeNoEffect
	case state != BlockDone:
		return LifeUnproved
	case effect == EffectNoEffect:
		return LifeAbandoned
	case len(inverse.Kept()) != 0:
		return LifeRetained
	case len(inverse.Leaving()) != 0 || len(inverse.Takers()) != 0:
		return LifeLeaving
	}
	return LifeAbsent
}

type Member struct {
	Operation string
	Plan      Plan
	States    BlockStates
	Effects   map[string]EffectState
	Completed bool
	TakenBack []string
	Whole     bool
	Restores  string
}

type Holding struct {
	Block       Block
	Created     Block
	Holder      int
	Incarnation int
	State       BlockState
	Life        Life
}

type Ownership struct {
	members  []Member
	holdings []Holding
	at       map[string]int
	damage   error
}

func Fold(members ...Member) Ownership {
	o := Ownership{members: members, at: map[string]int{}}
	for index, member := range members {
		if member.Plan.Verb == Apply {
			o.apply(index)
			continue
		}
		o.remove(index)
	}
	return o
}

func LineageOf(members ...Member) (Plan, error) { return Fold(members...).Plan() }

func (o *Ownership) apply(index int) {
	member := o.members[index]
	earlier := map[string]bool{}
	for id, at := range o.at {
		earlier[id] = !o.takenBack(o.holdings[at])
	}
	for _, block := range member.Plan.Blocks {
		at, held := o.at[block.ID]
		if held && !o.takenBack(o.holdings[at]) {
			o.fail(planError("lifecycle lineage repeats the block " + block.ID))
			continue
		}
		if held {
			o.release(block.ID)
		}
		for _, prerequisite := range block.Prerequisites {
			if !earlier[prerequisite] {
				o.fail(planError("lifecycle block " + block.ID + " has the prerequisite " + prerequisite + ", which no earlier plan holds"))
			}
		}
		state := member.States.Of(block.ID)
		o.hold(Holding{Block: block, Created: block, Holder: index, Incarnation: index, State: state,
			Life: LifeAfter(LifeAbsent, Apply, state, member.Effects[block.ID], nil)})
	}
	if member.Restores == "" {
		return
	}
	for _, holding := range slices.Clone(o.holdings) {
		if o.takenBack(holding) && o.members[holding.Holder].Operation == member.Restores {
			o.release(holding.Block.ID)
		}
	}
}

func (o *Ownership) remove(index int) {
	member := o.members[index]
	for _, id := range member.TakenBack {
		holding, lingers := Holding{Block: Block{BlockDefinition: BlockDefinition{ID: id}}, Incarnation: -1}, false
		if at, held := o.at[id]; held {
			holding = o.holdings[at]
			lingers = o.members[holding.Holder].Plan.Verb == Destroy && slices.Contains([]Life{LifeRetained, LifeLeaving, LifeAbandoned}, holding.Life)
		}
		if !lingers {
			holding.State, holding.Life = BlockDone, LifeAbsent
		}
		holding.Holder = index
		o.hold(holding)
	}
	for _, block := range member.Plan.Blocks {
		if IsStopGate(block.BlockDefinition) {
			continue
		}
		holding := Holding{Incarnation: -1, Life: LifeAbsent}
		if at, held := o.at[block.ID]; held {
			holding = o.holdings[at]
		}
		state := member.States.Of(block.ID)
		holding.Block, holding.Holder, holding.State = block, index, state
		holding.Life = LifeAfter(holding.Life, Destroy, state, member.Effects[block.ID], block.Inverse)
		o.hold(holding)
	}
	for o.settleLeaving() {
	}
	if member.Whole {
		for _, holding := range slices.Clone(o.holdings) {
			if holding.Holder != index {
				o.release(holding.Block.ID)
			}
		}
	}
}

func (o *Ownership) hold(holding Holding) {
	if at, held := o.at[holding.Block.ID]; held {
		o.holdings[at] = holding
		return
	}
	o.at[holding.Block.ID] = len(o.holdings)
	o.holdings = append(o.holdings, holding)
}

func (o *Ownership) release(id string) {
	at := o.at[id]
	o.holdings = slices.Delete(o.holdings, at, at+1)
	delete(o.at, id)
	for index := at; index < len(o.holdings); index++ {
		o.at[o.holdings[index].Block.ID] = index
	}
}

func (o *Ownership) settleLeaving() bool {
	settled := false
	for index, holding := range o.holdings {
		if holding.Life != LifeLeaving || holding.Block.Inverse == nil {
			continue
		}
		if !slices.ContainsFunc(append(holding.Block.Inverse.Leaving(), holding.Block.Inverse.Takers()...), func(id string) bool {
			at, held := o.at[id]
			return !held || !o.takenBack(o.holdings[at])
		}) {
			o.holdings[index].Life, settled = LifeAbsent, true
		}
	}
	return settled
}

func (o *Ownership) fail(err error) {
	if o.damage == nil {
		o.damage = err
	}
}

func (o Ownership) takenBack(h Holding) bool {
	return o.members[h.Holder].Plan.Verb == Destroy && h.State == BlockDone && h.Life == LifeAbsent
}

func (o Ownership) TakenBack(holding Holding) bool { return o.takenBack(holding) }

func (o Ownership) Holding(id string) (Holding, bool) {
	at, held := o.at[id]
	if !held {
		return Holding{}, false
	}
	return o.holdings[at], true
}

func (o Ownership) Holdings() []Holding { return slices.Clone(o.holdings) }

// Err reports an inconsistency discovered while folding the lineage.
func (o Ownership) Err() error { return o.damage }

// OwnedObject projects the deciding step of an API object. Blocks remain
// in the fold's member and plan order.
type OwnedObject struct {
	Kind      string
	Object    string
	Blocks    []string
	Verb      Verb
	Operation string
	State     BlockState
	Life      Life
	// MixedOwnership marks an object with some steps held and others
	// taken back. It does not say whether the taken-back steps ever ran.
	MixedOwnership bool
	// CurrentRemoval and PreviousRemoval summarize actual removal plan
	// steps. Carried take-backs may represent steps that never ran.
	CurrentRemoval  ObjectRemoval
	PreviousRemoval BlockState
	Retained        bool
	Abandoned       []string
	hasHeldStep     bool
}

// HeldLife describes the effects attributed to the object for inventory
// listings. The deciding step can be absent while a sibling holds effects.
// An untouched replacement preserves residue left by its prior removal.
func (o OwnedObject) HeldLife() Life {
	switch {
	case len(o.Abandoned) != 0:
		return LifeAbandoned
	case o.Retained && o.PreviousRemoval == BlockDone && !ValidBlockState(o.CurrentRemoval.Started):
		return LifeRetained
	case o.Life == LifeAbsent && o.hasHeldStep:
		return LifeUnproved
	default:
		return o.Life
	}
}

// ObjectRemoval records the least settled started step and whether the
// current removal has pending steps for this object.
type ObjectRemoval struct {
	Started BlockState
	Pending bool
}

const (
	inventoryUnknown = iota
	inventoryRunning
	inventoryUnproved
	inventoryWorking
	inventoryFailed
	inventoryPending
	inventoryAbandoned
	inventoryRetained
	inventoryRealized
	inventoryAbsent
)

type inventoryRow struct {
	object    OwnedObject
	rank      int
	current   int
	done      bool
	pending   bool
	takenBack bool
	kept      bool
}

// Inventory groups the verified holdings by kind and object. A damaged
// fold returns nil. A verified fold with no named holdings returns an
// empty slice.
func (o Ownership) Inventory() []OwnedObject {
	if o.damage != nil {
		return nil
	}
	rows := map[[2]string]*inventoryRow{}
	for _, holding := range o.holdings {
		block := holding.Block
		if block.Kind == "" || block.Object == "" || IsStopGate(block.BlockDefinition) {
			continue
		}
		holder := o.members[holding.Holder]
		key := [2]string{block.Kind, block.Object}
		row := rows[key]
		if row == nil {
			row = &inventoryRow{object: OwnedObject{Kind: block.Kind, Object: block.Object}, rank: inventoryAbsent + 1, current: -1}
			rows[key] = row
		}
		row.object.Blocks = append(row.object.Blocks, block.ID)
		row.object.hasHeldStep = row.object.hasHeldStep || holding.Life != LifeAbsent
		if holding.Life == LifeAbandoned {
			row.object.Abandoned = append(row.object.Abandoned, block.ID)
		}
		if holding.Life == LifeRetained || holding.Life == LifeLeaving {
			row.object.Retained = true
		}
		if rank := inventoryRank(holding); rank < row.rank ||
			rank == inventoryPending && row.rank == inventoryPending && holder.Plan.Verb == Destroy && row.object.Verb != Destroy {
			row.rank = rank
			row.object.Verb, row.object.Operation = holder.Plan.Verb, holder.Operation
			row.object.State, row.object.Life = holding.State, holding.Life
		}
		if holder.Plan.Verb == Apply && holding.State != BlockPending {
			row.kept = true
		}
		if holding.Holder > row.current {
			row.current, row.done, row.pending, row.takenBack = holding.Holder, false, false, false
		}
		if holding.Holder == row.current && holder.Plan.Verb == Destroy {
			row.takenBack = row.takenBack || o.takenBack(holding)
			if slices.ContainsFunc(holder.Plan.Blocks, func(next Block) bool { return next.ID == block.ID }) {
				row.done = row.done || holding.State == BlockDone
				row.pending = row.pending || holding.State == BlockPending
			}
		}
	}
	o.readObjectRemovals(rows)
	out := make([]OwnedObject, 0, len(rows))
	for _, row := range rows {
		// A replacement can inherit a taken-back block that its own plan
		// never names. Only partial progress in the same removal makes a
		// pending sibling unknown. A taken-back step, including one
		// discarded before it ran or inherited by a replacement,
		// prevents a kept apply sibling from proving the whole object.
		if (row.done && row.pending || row.takenBack && row.kept) && row.rank > inventoryFailed {
			row.object.Verb, row.object.Operation = Destroy, o.members[row.current].Operation
			row.object.State, row.object.Life = BlockUnknown, LifeUnproved
			row.object.MixedOwnership = true
		}
		out = append(out, row.object)
	}
	slices.SortFunc(out, func(a, b OwnedObject) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Object, b.Object))
	})
	return out
}

// readObjectRemovals keeps each object's current and preceding removal
// state distinct. The nearest earlier removal that started the object is
// the one an untouched replacement can describe. A restored incarnation
// cannot inherit an older step's removal state.
func (o Ownership) readObjectRemovals(rows map[[2]string]*inventoryRow) {
	last := len(o.members) - 1
	for index := last; index >= 0 && o.members[index].Plan.Verb == Destroy; index-- {
		member := o.members[index]
		reads := map[[2]string]ObjectRemoval{}
		for _, block := range member.Plan.Blocks {
			holding, found := o.Holding(block.ID)
			if !found || holding.Incarnation >= index {
				continue
			}
			key := [2]string{block.Kind, block.Object}
			row := rows[key]
			if row == nil || index != last && ValidBlockState(row.object.PreviousRemoval) {
				continue
			}
			state := member.States.Of(block.ID)
			read := reads[key]
			if state == BlockPending {
				read.Pending = true
			} else if !ValidBlockState(read.Started) || inventoryRank(Holding{State: state}) < inventoryRank(Holding{State: read.Started}) {
				read.Started = state
			}
			reads[key] = read
		}
		for key, read := range reads {
			if index == last {
				rows[key].object.CurrentRemoval = read
			} else {
				rows[key].object.PreviousRemoval = read.Started
			}
		}
	}
}

func inventoryRank(holding Holding) int {
	switch {
	case holding.State == BlockUnknown:
		return inventoryUnknown
	case holding.State == BlockRunning:
		return inventoryRunning
	case holding.Life == LifeUnproved:
		return inventoryUnproved
	case holding.Life == LifeRemoving || holding.Life == LifeRealizing:
		return inventoryWorking
	case holding.State == BlockFailed || holding.Life == LifePartial || holding.Life == LifeInconclusive || holding.Life == LifeNoEffect:
		return inventoryFailed
	// A pending removal takes precedence over settled siblings even when
	// it inherits an earlier apply's life. Otherwise a multi-step Machine
	// can appear as a completed apply while one of its steps is being removed.
	case holding.State == BlockPending:
		return inventoryPending
	case holding.Life == LifeAbandoned:
		return inventoryAbandoned
	case holding.Life == LifeRetained || holding.Life == LifeLeaving:
		return inventoryRetained
	case holding.Life == LifeRealized:
		return inventoryRealized
	default:
		return inventoryAbsent
	}
}

func (o Ownership) Unfinished() []Holding {
	var unfinished []Holding
	for _, holding := range o.holdings {
		if o.members[holding.Holder].Plan.Verb == Apply && holding.State != BlockDone {
			unfinished = append(unfinished, holding)
		}
	}
	return unfinished
}

func (o Ownership) Covered() []Holding {
	var covered []Holding
	for _, holding := range o.holdings {
		holder := o.members[holding.Holder]
		switch {
		case holder.Plan.Verb != Apply && holding.State != BlockDone,
			holder.Plan.Verb == Apply && (holder.Completed || holding.State != BlockPending):
			covered = append(covered, holding)
		}
	}
	return covered
}

func (o Ownership) Plan() (Plan, error) { return o.planOf(func(Holding) bool { return true }) }

func (o Ownership) CoveredPlan() (Plan, error) {
	covered := map[string]bool{}
	for _, holding := range o.Covered() {
		covered[holding.Block.ID] = true
	}
	return o.planOf(func(holding Holding) bool { return covered[holding.Block.ID] })
}

func (o Ownership) planOf(keep func(Holding) bool) (Plan, error) {
	if o.damage != nil {
		return Plan{}, o.damage
	}
	last := len(o.members) - 1
	for last >= 0 && o.members[last].Plan.Verb != Apply {
		last--
	}
	if last < 0 {
		return Plan{}, planError("a lineage needs at least one plan")
	}
	var definitions []BlockDefinition
	for _, holding := range o.holdings {
		if holding.Incarnation < 0 || o.takenBack(holding) || !keep(holding) {
			continue
		}
		definition := clone(holding.Created.BlockDefinition)
		definition.Dependencies = append(definition.Dependencies, definition.Prerequisites...)
		slices.Sort(definition.Dependencies)
		definition.Dependencies = slices.Compact(definition.Dependencies)
		definition.Prerequisites = nil
		definitions = append(definitions, definition)
	}
	result, err := NewPlan(Apply, definitions)
	if err != nil {
		return Plan{}, err
	}
	return result.WithPreparation(o.members[last].Plan.Preparation)
}
