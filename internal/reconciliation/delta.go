package reconciliation

import (
	"bytes"
	"encoding/json"
	"slices"
)

type Change string

const (
	Same    Change = "same"
	Added   Change = "added"
	Removed Change = "removed"
	Changed Change = "changed"
)

type BlockChange struct {
	Block   string
	Kind    string
	Object  string
	Change  Change
	Request bool
	Edges   []EdgeChange
}

type EdgeKind string

const (
	EdgeDependency   EdgeKind = "dependency"
	EdgePrerequisite EdgeKind = "prerequisite"
	EdgeExclusive    EdgeKind = "exclusive"
	EdgeThrottle     EdgeKind = "throttle"
)

type EdgeChange struct {
	Kind           EdgeKind
	Added, Removed []string
}

type ObjectChange struct {
	Kind   string
	Object string
	Change Change
	Blocks []string
}

type Delta []BlockChange

func Compare(frozen, fresh Plan) Delta {
	planned := make(map[string]Block, len(fresh.Blocks))
	for _, block := range fresh.Blocks {
		planned[block.ID] = block
	}
	delta := make(Delta, 0, len(frozen.Blocks)+len(fresh.Blocks))
	for _, block := range frozen.Blocks {
		theirs, found := planned[block.ID]
		change := BlockChange{Block: block.ID, Kind: block.Kind, Object: block.Object, Change: Same}
		switch {
		case !found:
			change.Change = Removed
		default:
			change.Request, change.Edges = differentRequest(block, theirs), edgeChanges(block, theirs)
			if change.Request || len(change.Edges) != 0 {
				change.Change = Changed
			}
		}
		delta = append(delta, change)
		delete(planned, block.ID)
	}
	for _, block := range fresh.Blocks {
		if _, extra := planned[block.ID]; extra {
			delta = append(delta, BlockChange{Block: block.ID, Kind: block.Kind, Object: block.Object, Change: Added})
		}
	}
	return delta
}

func (d Delta) First() (BlockChange, bool) {
	for _, change := range d {
		if change.Change != Same {
			return change, true
		}
	}
	return BlockChange{}, false
}

func (d Delta) Count(change Change) int {
	count := 0
	for _, entry := range d {
		if entry.Change == change {
			count++
		}
	}
	return count
}

func (c BlockChange) WaitsFor() []string {
	var waits []string
	for _, edge := range c.Edges {
		if edge.Kind == EdgeDependency || edge.Kind == EdgePrerequisite {
			waits = append(waits, edge.Added...)
		}
	}
	return waits
}

func (d Delta) RequestChanged() bool {
	return slices.ContainsFunc(d, func(entry BlockChange) bool {
		return entry.Change == Added || entry.Change == Removed || entry.Change == Changed && entry.Request
	})
}

func (d Delta) EdgeOnly() bool {
	_, differs := d.First()
	return differs && !d.RequestChanged()
}

func (d Delta) Objects() []ObjectChange {
	var objects []ObjectChange
	position := map[string]int{}
	for _, entry := range d {
		key := entry.Kind + "/" + entry.Object
		index, seen := position[key]
		if !seen {
			index = len(objects)
			position[key] = index
			objects = append(objects, ObjectChange{Kind: entry.Kind, Object: entry.Object, Change: entry.Change})
		} else if objects[index].Change != entry.Change {
			objects[index].Change = Changed
		}
		objects[index].Blocks = append(objects[index].Blocks, entry.Block)
	}
	return objects
}

func differentRequest(frozen, fresh Block) bool {
	ours, theirs := requestEffects(frozen), requestEffects(fresh)
	return ours == nil || theirs == nil || !bytes.Equal(ours, theirs)
}

func requestEffects(block Block) []byte {
	block.Dependencies, block.Prerequisites, block.Exclusive, block.Throttle = nil, nil, nil, ""
	return effects(block)
}

func edgeChanges(frozen, fresh Block) []EdgeChange {
	var changes []EdgeChange
	for _, edge := range []struct {
		kind        EdgeKind
		ours, their []string
	}{
		{EdgeDependency, frozen.Dependencies, fresh.Dependencies},
		{EdgePrerequisite, frozen.Prerequisites, fresh.Prerequisites},
		{EdgeExclusive, frozen.Exclusive, fresh.Exclusive},
		{EdgeThrottle, throttleOf(frozen), throttleOf(fresh)},
	} {
		if slices.Equal(edge.ours, edge.their) && (edge.kind != EdgeDependency || (edge.ours == nil) == (edge.their == nil)) {
			continue
		}
		changes = append(changes, EdgeChange{Kind: edge.kind, Added: missingFrom(edge.their, edge.ours), Removed: missingFrom(edge.ours, edge.their)})
	}
	return changes
}

func throttleOf(block Block) []string {
	if block.Throttle == "" {
		return nil
	}
	return []string{block.Throttle}
}

func missingFrom(values, other []string) []string {
	var missing []string
	for _, value := range values {
		if !slices.Contains(other, value) && !slices.Contains(missing, value) {
			missing = append(missing, value)
		}
	}
	return missing
}

func effects(block Block) []byte {
	block.Description, block.Impacts = "", nil
	groups := make([]Group, 0, len(block.Groups))
	for _, group := range block.Groups {
		group.Description = ""
		groups = append(groups, group)
	}
	block.Groups = groups
	if block.Inverse != nil {
		block.Inverse = &Inverse{LeavesWith: block.Inverse.LeavesWith, Basis: block.Inverse.Basis, KeptHosts: block.Inverse.KeptHosts, Blanks: block.Inverse.Blanks, Covers: block.Inverse.Covers, Needs: block.Inverse.Needs, Survivors: block.Inverse.Survivors, Recorded: block.Inverse.Recorded, Hosts: block.Inverse.Hosts, Influence: block.Inverse.Influence, Relaxed: block.Inverse.Relaxed}
		if !block.Inverse.Stated() {
			block.Inverse = nil
		}
	}
	encoded, err := json.Marshal(block)
	if err != nil {
		return nil
	}
	return encoded
}
