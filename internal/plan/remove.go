package plan

import (
	"fmt"
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
)

// Removal is a unit that `destroy` takes away, as its record knows it: with the input that it was built from.
type Removal struct {
	*Unit           // Needs are those of the record. Object is nil for a cluster that others run.
	In     []string // what it stands in, when all of that goes (DESTROY-81)
	Uses   string   // the removed unit that it needs, and that stands beside it in something that stays (DESTROY-81)
	With   []string // the units that hold it: it goes together with them, and nothing is called for it (DESTROY-83)
	Behind []string // the units that must be gone before (DESTROY-82)
}

// Remove gives the named units, what stands in them, and what cannot be without them there, each one behind those that must
// be gone before.
func Remove(records map[string]Record, ids []string, old Old) ([]*Removal, error) {
	g := goes(records, ids, old, true)
	r := removals{all: g.all, models: g.models}
	var problems fail.List
	for _, id := range slices.Sorted(maps.Keys(g.errors)) {
		problems = append(problems, g.errors[id])
	}
	for _, id := range slices.Sorted(maps.Keys(g.places)) {
		for _, member := range g.places[id] { // only a cluster can stay when something goes in which it stands
			if g.all[id] == nil && g.all[member] != nil {
				e := fail.New("destroy.member", "it is a member of %s, which stays", id)
				e.Object = member
				e.Next = "Take the machine out of the cluster with the tools of its vendor, then run `bootwright forget --name " + member +
					"`. Or name the cluster too, when it shall go."
				problems = append(problems, e)
			}
		}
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
			if slices.Contains(theirs.Needs, id) || slices.Contains(records[other].On, id) {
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

// going finds what goes with the named units (DESTROY-81).
type going struct {
	records map[string]Record
	old     Old
	all     map[string]*Removal
	units   map[string]*Unit // each one that was looked at
	models  map[string]*input.Model
	places  map[string][]string
	errors  map[string]*fail.Error // nobody knows what these units stand in
}

// goes finds the named units and what stands in them. beside adds what needs one of them in a place that stays. What a unit
// stands in is always something that it needs, so nothing has to be known about any other unit.
func goes(records map[string]Record, ids []string, old Old, beside bool) *going {
	g := &going{records: records, old: old, all: map[string]*Removal{}, units: map[string]*Unit{}, models: map[string]*input.Model{},
		places: map[string][]string{}, errors: map[string]*fail.Error{}}
	for _, id := range ids {
		g.all[id] = &Removal{Unit: g.unit(id)}
	}
	for queue := slices.Sorted(maps.Keys(g.all)); len(queue) > 0; queue = queue[1:] {
		for _, id := range slices.Sorted(maps.Keys(records)) {
			if g.all[id] != nil || !slices.Contains(records[id].Needs, queue[0]) {
				continue
			}
			one := &Removal{Unit: g.unit(id)}
			switch place := g.places[id]; {
			case g.gone(place):
				one.In = place
			case beside && place != nil && slices.Equal(place, g.places[queue[0]]):
				one.Uses = queue[0]
			default:
				continue
			}
			g.all[id], queue = one, append(queue, id)
		}
	}
	return g
}

// gone says whether all of a place goes. A part of it that has no record any more is gone already.
func (g *going) gone(place []string) bool {
	stays := func(id string) bool { _, known := g.records[id]; return known && g.all[id] == nil }
	return !slices.ContainsFunc(place, stays) && slices.ContainsFunc(place, func(id string) bool { return g.all[id] != nil })
}

// unit gives a unit as it was built, and finds out what it stands in.
func (g *going) unit(id string) *Unit {
	if g.units[id] != nil {
		return g.units[id]
	}
	unit, model, err := recorded(id, g.records[id], g.old)
	if err != nil {
		unit, g.errors[id] = &Unit{ID: id}, err
	} else if g.models[id] = model; unit.Object != nil {
		g.places[id] = place(model, unit.Object, unit.Target, g.records[id].HandedOver)
	}
	g.units[id] = unit
	return unit
}

// place names what a thing stands in directly, as the table "What a removal takes" of destroy.md. Something on its own has
// no place. A workload stands in the primary, and in all members together once Git owns it (GROUPS-10).
func place(m *input.Model, o, target *input.Object, handedOver bool) (all []string) {
	switch {
	case target != nil:
		for i, one := range target.StandsFor() {
			if i == 0 || handedOver {
				all = append(all, one.ID())
			}
		}
		return all
	case o.Kind.MemberOf != "":
		for _, r := range o.References {
			if r.Path == o.Kind.MemberOf {
				return []string{r.Object.ID()}
			}
		}
	case o.Kind.Name == "ArtifactServer":
		return []string{"Machine/" + o.Text("spec.machineRef")}
	case o.Kind.Name == "GitRepository":
		return []string{"GitServer/" + o.Text("spec.serverRef")}
	case o.Kind.Name == "GitServer":
		if binding := m.Object("AddonBinding", o.Text("spec.addonBindingRef")); binding != nil {
			return []string{input.UnitID(binding, m.Targets(binding)[0])} // exactly one (GIT-4)
		}
	case o.Kind.Name == "Machine":
		if host := Host(m, o); host != nil {
			return []string{host.ID()}
		}
	}
	for _, member := range Members(m, o) { // a cluster; anything else has none
		all = append(all, member.ID())
	}
	return all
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

// Forget gives the named units and what stands in them, each one behind what stands in it (DESTROY-86). unknown are those
// that need one of them, and of which nobody knows what they stand in.
func Forget(records map[string]Record, ids []string, old Old) (gone []*Removal, unknown []string) {
	g := goes(records, ids, old, false)
	units := map[string]*Unit{}
	for id, one := range g.all {
		units[id] = one.Unit
	}
	order, _ := ordered(units, func(u *Unit) []string { return g.places[u.ID] })
	for _, u := range slices.Backward(order) {
		gone = append(gone, g.all[u.ID])
	}
	for _, id := range slices.Sorted(maps.Keys(g.errors)) {
		if g.all[id] == nil {
			unknown = append(unknown, id)
		}
	}
	return gone, unknown
}

// Unfinished names what `destroy` goes on with, of the units with which it has begun (DESTROY-89). One that stands in
// something that is not done either goes with that.
func Unfinished(records map[string]Record, begun []string, old Old) []string {
	g, named := goes(records, begun, old, false), map[string]bool{}
	for _, id := range begun {
		undone := slices.DeleteFunc(slices.Clone(g.places[id]), func(place string) bool { r, known := records[place]; return !known || r.Done })
		for _, place := range undone {
			if !slices.Contains(begun, place) { // `apply` has begun with it again; else it speaks for itself
				named[place] = true
			}
		}
		if len(undone) == 0 {
			named[id] = true
		}
	}
	return slices.Sorted(maps.Keys(named))
}
