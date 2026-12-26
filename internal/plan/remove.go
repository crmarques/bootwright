package plan

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
)

// Removal is a unit that `destroy` takes away, as its record knows it: with the input that it was built from.
type Removal struct {
	*Unit           // Needs are those of the record. Object is nil for a cluster that others run.
	Why    string   // the removed unit that it needs, or empty when the operator named it (DESTROY-81)
	With   []string // the units that hold it: it goes together with them, and nothing is called for it (DESTROY-83)
	Behind []string // the units that must be gone before (DESTROY-82)
}

// Remove gives the named units and all that need them, each one behind those that must be gone before.
func Remove(records map[string]Record, ids []string, old Old) ([]*Removal, error) {
	why := map[string]string{}
	for _, id := range ids {
		why[id] = ""
	}
	for queue := slices.Sorted(slices.Values(ids)); len(queue) > 0; queue = queue[1:] {
		for _, id := range slices.Sorted(maps.Keys(records)) {
			if _, goes := why[id]; !goes && slices.Contains(records[id].Needs, queue[0]) {
				why[id] = queue[0]
				queue = append(queue, id)
			}
		}
	}
	r := removals{all: map[string]*Removal{}, models: map[string]*input.Model{}}
	var problems fail.List
	for _, id := range slices.Sorted(maps.Keys(why)) {
		unit, model, err := recorded(id, records[id], old)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		r.all[id], r.models[id] = &Removal{Unit: unit, Why: why[id]}, model
	}
	if len(problems) > 0 {
		return nil, problems.Err()
	}
	for id, one := range r.all {
		one.With = r.holders(id)
		if one.Object != nil {
			one.Loses = lostByRemoval(r.models[id], one.Unit)
			problems = append(problems, taken(r.models[id], one.Unit, records, true)...)
		}
		for other, theirs := range r.all {
			if slices.Contains(theirs.Needs, id) {
				one.Behind = append(one.Behind, other)
			}
		}
		if one.With == nil && (records[id].HandedOver || records[id].Offered) {
			engine := r.engine(one.Target)
			if engine == "" {
				problems = append(problems, inGit(id, records[id].HandedOver))
			}
			one.Behind = append(one.Behind, engine)
		}
	}
	if len(problems) > 0 {
		return nil, problems.Err()
	}
	// An add-on that goes with its target uses what it names until the target is gone. So that waits for the target too,
	// but not when the target itself stands on it.
	for _, id := range slices.Sorted(maps.Keys(r.all)) {
		one := r.all[id]
		for _, other := range slices.Sorted(slices.Values(one.Behind)) {
			for _, target := range r.all[other].With {
				if r.all[other].Run != nil && !r.waits(target, id) {
					one.Behind = append(one.Behind, target)
				}
			}
		}
		slices.Sort(one.Behind)
		one.Behind = slices.Compact(one.Behind)
	}
	units := map[string]*Unit{}
	for id, one := range r.all {
		units[id] = one.Unit
	}
	order, err := ordered(units, func(u *Unit) []string { return r.all[u.ID].Behind })
	found := make([]*Removal, len(order))
	for i, u := range order {
		found[i] = r.all[u.ID]
	}
	return found, err
}

// recorded gives a unit as it was built, and the input of that time.
func recorded(id string, r Record, old Old) (*Unit, *input.Model, *fail.Error) {
	model, err := old(r.Commit)
	unit := &Unit{ID: id}
	if err == nil {
		if found := Find(model, id); found != nil {
			unit = found
		} else if Object(model, id) == nil {
			err = fmt.Errorf("it does not name %s", id)
		}
	}
	if err != nil {
		e := fail.New("destroy.not-removable", "the input of the commit %s, from which it was built, cannot be used: %s", r.Commit, err)
		e.Object = id
		e.Next = "Bring this commit back into the input repository, or use the version of Bootwright that built it. Only when nobody needs it, " +
			"remove it by hand, then run `bootwright forget`."
		return nil, nil, e
	}
	unit.Needs = r.Needs
	return unit, model, nil
}

func inGit(id string, owned bool) *fail.Error {
	e := fail.New("destroy.in-git", "Git owns this add-on, and the engine would bring it back")
	e.Object, e.Next = id, "Remove its engine file in Git, then run `bootwright forget`."
	if !owned {
		e.Message = "the engine of its cluster was not finished, and can have this add-on already"
		e.Next = "Finish the engine with `bootwright apply`. Then remove the engine file of the add-on in Git, and run `bootwright forget`."
	}
	return e
}

type removals struct {
	all    map[string]*Removal
	models map[string]*input.Model
}

// engine gives the removed engine on a cluster, or an empty text. After its removal nothing brings an add-on back.
func (r removals) engine(on *input.Object) string {
	for id, one := range r.all {
		if one.Object != nil && one.Object.Kind.Name == "GitOpsEngine" && one.Target.ID() == on.ID() {
			return id
		}
	}
	return ""
}

// waits says whether one removal is another one, or must come after it.
func (r removals) waits(id, after string) bool {
	seen := map[string]bool{}
	var visit func(id string) bool
	visit = func(id string) bool {
		if seen[id] {
			return false
		}
		seen[id] = true
		return id == after || slices.ContainsFunc(r.all[id].Behind, visit)
	}
	return visit(id)
}

// holders gives the removed units with which a unit goes, or nil when it must be removed by itself. One that stands in
// something that goes with something else goes with that.
func (r removals) holders(id string) []string {
	one := r.all[id]
	if one.Object == nil {
		return nil
	}
	found := map[string]bool{}
	for _, holder := range holders(r.models[id], one.Object, one.Target) {
		if r.all[holder] == nil {
			return nil
		}
		outer := r.holders(holder)
		if outer == nil {
			outer = []string{holder}
		}
		for _, id := range outer {
			found[id] = true
		}
	}
	return slices.Sorted(maps.Keys(found))
}

// holders names what a thing stands in, so that it is gone when all of that is gone. A thing on its own has none.
func holders(m *input.Model, o, target *input.Object) []string {
	switch {
	case target != nil:
		if target.Built() && target.Get("spec.os.provided") == nil {
			return []string{target.ID()}
		}
	case o.Kind.MemberOf != "":
		for _, r := range o.References {
			if r.Path == o.Kind.MemberOf {
				return []string{r.Object.ID()}
			}
		}
	case o.Kind.Name == "GitRepository":
		return holders(m, m.Object("GitServer", o.Text("spec.serverRef")), nil)
	case o.Kind.Name == "GitServer":
		if binding := m.Object("AddonBinding", o.Text("spec.addonBindingRef")); binding != nil {
			return []string{input.UnitID(binding, m.Targets(binding)[0])} // exactly one (GIT-4)
		}
	case o.Kind.Name == "Machine":
		if host := Host(m, o); host != nil && host.Built() {
			return []string{host.ID()}
		}
	default: // a cluster stands in its members
		var all []string
		for _, member := range Members(m, o) {
			outer := holders(m, member, nil)
			if outer == nil {
				return nil
			}
			all = append(all, outer...)
		}
		return all
	}
	return nil
}

// Forget refuses to drop the record of a unit that another one needs (DESTROY-86). It gets the needs in every record.
func Forget(needs map[string][]string, ids []string) error {
	var needed fail.List
	for _, id := range ids {
		var by []string
		for _, other := range slices.Sorted(maps.Keys(needs)) {
			if slices.Contains(needs[other], id) && !slices.Contains(ids, other) {
				by = append(by, other)
			}
		}
		if by != nil {
			e := fail.New("destroy.needed", "it is still needed by %s", strings.Join(by, ", "))
			e.Object = id
			e.Next = "Name these units too, but only when they are gone or when others run them now: `forget` also deletes the logins that they gave."
			needed = append(needed, e)
		}
	}
	return needed.Err()
}
