package machine

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

type HostRelation string

const (
	Realizes HostRelation = "realizes"
	Claims   HostRelation = "claims"
	Prepares HostRelation = "prepares"
	RunsOn   HostRelation = "runs-on"
	NodeOf   HostRelation = "node-of"
)

func (r HostRelation) Own() bool {
	return r == Realizes || r == Claims || r == Prepares
}

type HeldBlock struct {
	ID       string
	Relation HostRelation
	OwnershipState
}

// HoldsMachine includes only steps responsible for the Machine itself whose
// removal has yet to prove absence.
func (b HeldBlock) HoldsMachine() bool {
	return b.Relation.Own() && b.Life != LifeAbsent && !b.takenBack()
}

func (b HeldBlock) takenBack() bool {
	return b.Verb == VerbDestroy && b.State == BlockDone && (b.Life == "" || b.Life == LifeAbsent)
}

// Progress chooses the least settled own step, using a completed removal of
// the realization or claim only when no own step remains. Removing all of a
// provided Machine's preparations leaves it available for a fresh apply.
func Progress(blocks []HeldBlock) OwnershipState {
	var current, removed OwnershipState
	for _, block := range blocks {
		if !block.Relation.Own() {
			continue
		}
		if block.takenBack() {
			if block.Relation != Prepares {
				removed = block.OwnershipState
			}
			continue
		}
		if current.State == "" || precedes(block.OwnershipState, current) {
			current = block.OwnershipState
		}
	}
	if current.State == "" {
		return removed
	}
	if removed.State != "" && current.Verb == VerbApply && Settlement(current.State) >= Settlement(BlockPending) {
		return OwnershipState{Verb: VerbDestroy, State: BlockUnknown, MixedOwnership: true}
	}
	current.MixedOwnership = current.MixedOwnership || removed.State != ""
	return current
}

func precedes(a, b OwnershipState) bool {
	left, right := Settlement(a.State), Settlement(b.State)
	if left != right {
		return left < right
	}
	switch a.State {
	case BlockPending:
		return a.Verb == VerbDestroy && b.Verb != VerbDestroy
	case BlockDone:
		return residueRank(a.Life) < residueRank(b.Life)
	}
	return false
}

func residueRank(life string) int {
	switch life {
	case LifeAbandoned:
		return 0
	case LifeLeaving, LifeRetained:
		return 1
	default:
		return 2
	}
}

// Settlement ranks the step an operator must act on first.
func Settlement(state string) int {
	switch state {
	case BlockRunning:
		return 1
	case BlockFailed:
		return 2
	case BlockPending:
		return 3
	case BlockDone:
		return 4
	default:
		return 0
	}
}

type ProgressRow struct {
	Name      string
	Site      string
	Declared  bool
	Lifecycle string
	Blocking  []string
}

// ProgressRows lists the selected Machines and Machines with remaining own
// effects in name order. A nil catalog leaves declaration membership unknown.
func ProgressRows(catalog *api.Catalog, held map[string][]HeldBlock) []ProgressRow {
	names := map[string]api.Object{}
	if catalog != nil {
		for _, object := range catalog.OfKind(api.Machine) {
			names[object.Name()] = object
		}
	}
	for name, blocks := range held {
		if _, declared := names[name]; !declared && slices.ContainsFunc(blocks, HeldBlock.HoldsMachine) {
			names[name] = api.Object{}
		}
	}
	rows := make([]ProgressRow, 0, len(names))
	for name, declaration := range names {
		blocks := held[name]
		blocking := []string{}
		for _, block := range blocks {
			if block.Relation.Own() && block.ID != "" && block.State != BlockDone {
				blocking = append(blocking, block.ID)
			}
		}
		rows = append(rows, ProgressRow{
			Name: name, Site: Site(declaration), Declared: declaration.Name() != "",
			Lifecycle: LifecyclePosition(Progress(blocks)), Blocking: slices.Compact(blocking),
		})
	}
	slices.SortFunc(rows, func(a, b ProgressRow) int { return strings.Compare(a.Name, b.Name) })
	return rows
}

const (
	LifecycleNotApplied = "not-applied"
	LifecycleApplying   = "applying"
	LifecycleApplied    = "applied"
	LifecycleDestroying = "destroying"
	LifecycleDestroyed  = "destroyed"
	LifecycleRetained   = "retained"
	LifecycleAbandoned  = "abandoned"
	LifecycleFailed     = "failed"
	LifecycleUnknown    = "unknown"
)

// LifecyclePosition translates the frozen verb and the least settled state its blocks
// reached into the position an operator reads. A verb that has not completed
// names itself in progress, because a Machine halfway through a removal still
// owns what is not yet removed and must not read as one nothing has touched.
func LifecyclePosition(evidence OwnershipState) string {
	destroying := evidence.Verb == VerbDestroy
	switch evidence.State {
	case "":
		return LifecycleNotApplied
	case BlockUnknown:
		return LifecycleUnknown
	case BlockFailed:
		return LifecycleFailed
	case BlockDone:
		if destroying {
			switch evidence.Life {
			case LifeRetained, LifeLeaving:
				return LifecycleRetained
			case LifeAbandoned:
				return LifecycleAbandoned
			}
			return LifecycleDestroyed
		}
		return LifecycleApplied
	}
	if destroying {
		return LifecycleDestroying
	}
	return LifecycleApplying
}
