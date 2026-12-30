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
	In     []string // what it stands in, when all of that goes (DESTROY-81)
	Uses   string   // the removed unit that it needs, and that stands beside it in something that stays (DESTROY-81)
	With   []string // the units that hold it: it goes together with them, and nothing is called for it (DESTROY-83)
	Behind []string // the units that must be gone before (DESTROY-82)
}

// Root gives the clusters that have the root of the group of a workload that Git owns.
type Root func(id string) ([]string, error)

// Remove gives the named units, what stands in them, and what cannot be without them there, each one behind those that must
// be gone before.
func Remove(records map[string]Record, ids []string, old Old, root Root) ([]*Removal, error) {
	g := goes(records, ids, old, true, root)
	r := removals{all: g.all, models: g.models, records: records}
	var problems fail.List
	for _, id := range slices.Sorted(maps.Keys(g.errors)) {
		problems = append(problems, g.errors[id])
	}
	for _, id := range slices.Sorted(maps.Keys(g.units)) {
		if u := g.units[id]; g.all[id] == nil && u.Object != nil { // DESTROY-90
			problems = append(problems, g.leaves(u)...)
		}
	}
	if problems = append(problems, r.placed()...); len(problems) > 0 {
		return nil, problems.Err()
	}
	var before []string // the engines of workloads go before these, also when their cluster goes later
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
			on := []string{one.Target.StandsFor()[0].ID()}
			if there, asked := g.roots[id]; asked { // GROUPS-10
				if there != nil && !slices.Equal(there, on) {
					problems = append(problems, elsewhere(one.Unit, there))
					continue
				}
				on = there
			}
			for _, cluster := range on {
				engine := r.engine(cluster)
				if engine == "" {
					problems = append(problems, inGit(id, records[id].HandedOver))
				}
				before, one.Behind = append(before, engine), append(one.Behind, engine)
			}
		}
	}
	if len(problems) > 0 {
		return nil, problems.Err()
	}
	for _, engine := range before {
		r.all[engine].With = nil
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
	root    Root                   // nil for a command that contacts nothing
	roots   map[string][]string    // of each workload that Git owns: what root gave
}

// goes finds the named units and what stands in them. beside adds what needs one of them in a place that stays. What a unit
// stands in is always something that it needs, so nothing has to be known about any other unit.
func goes(records map[string]Record, ids []string, old Old, beside bool, root Root) *going {
	g := &going{records: records, old: old, all: map[string]*Removal{}, units: map[string]*Unit{}, models: map[string]*input.Model{},
		places: map[string][]string{}, errors: map[string]*fail.Error{}, root: root, roots: map[string][]string{}}
	for _, id := range ids {
		g.all[id] = &Removal{}
	}
	for _, id := range ids {
		g.all[id].Unit = g.unit(id)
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
		if g.places[id] = place(model, unit.Object, unit.Target); workload(unit) {
			g.atRoot(unit)
		}
	}
	g.units[id] = unit
	return unit
}

func workload(u *Unit) bool { return u.Run != nil && u.Target.Kind.Name == "ClusterGroup" }

// spans names where a run has something: on what it stands in, on what its record names, and on each member of the group whose
// root it places, which would lose everything some time after it (GROUPS-14). What has no record is gone already.
func (u *Unit) spans(records map[string]Record) []string {
	all := slices.Clone(records[u.ID].On)
	for _, named := range []*input.Object{u.Target, u.Run.Places()} {
		if named != nil {
			for _, one := range named.StandsFor() {
				all = append(all, one.ID())
			}
		}
	}
	return slices.DeleteFunc(all, func(id string) bool { _, known := records[id]; return !known })
}

// atRoot changes the place of a workload (GROUPS-10): before its hand-over it is the primary, then what has the root. When
// nobody has that, it is the primary too. Without a look, or when it goes with all members, all of them together are its place.
func (g *going) atRoot(u *Unit) {
	primary, stays := g.places[u.ID][:1], func(id string) bool { return g.all[id] == nil || g.unit(id).Object == nil } // or others run it
	if !g.records[u.ID].HandedOver {
		g.places[u.ID] = primary
	} else if with := g.gone(g.places[u.ID]) && holders(g.models[u.ID], u.Object, u.Target) != nil && !slices.ContainsFunc(u.spans(g.records), stays); g.root != nil && !with {
		on, err := g.root(u.ID)
		if err != nil {
			g.errors[u.ID] = fail.All(err)[0]
			return
		}
		if g.roots[u.ID], g.places[u.ID] = on, on; on == nil {
			g.places[u.ID] = primary
		}
	}
}

// leaves refuses to take away what a unit that stays has as a member (DESTROY-90).
func (g *going) leaves(u *Unit) (problems fail.List) {
	members := g.places[u.ID] // only a cluster can stay when something goes in which it stands
	if workload(u) {
		members = place(g.models[u.ID], u.Object, u.Target)
	}
	for _, member := range members {
		if g.all[member] == nil || workload(u) && g.fresh(u.ID, member) {
			continue
		}
		e := fail.New("destroy.member", "it is a member of %s, which stays", u.ID)
		e.Next = "Take the machine out of the cluster with the tools of its vendor, then run `bootwright forget --name " + member +
			"`. Or name the cluster too, when it shall go."
		if workload(u) {
			e = fail.New("destroy.member", "it is a member of %s, and %s stays", u.Target.ID(), u.ID)
			e.Next = "Move the workloads to another member when they are on this one, and name that in `primaryRef`. Then take the cluster out of the group, " +
				"run `bootwright apply`, and repeat this command."
		}
		e.Object = member
		problems = append(problems, e)
	}
	return problems
}

// fresh says that a member of a group was built anew since the workload was last connected to it, and is not finished. So it
// has nothing of the workload.
func (g *going) fresh(workload, member string) bool {
	return !g.records[member].Done && g.records[workload].Uses[member] != g.records[member].Made
}

// place names what a thing stands in directly, as the table "What a removal takes" of destroy.md. Something on its own has
// no place. For a workload, these are all members: see atRoot.
func place(m *input.Model, o, target *input.Object) (all []string) {
	switch {
	case target != nil:
		for _, one := range target.StandsFor() {
			all = append(all, one.ID())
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

// elsewhere refuses to remove a workload whose root is not on the primary that its record knows: what the record names is not
// what runs now (GROUPS-12).
func elsewhere(u *Unit, on []string) *fail.Error {
	e := fail.New("groups.primary", "the root of %s is on %s, and its last `apply` or `capture` knows %s as the primary", u.Target.ID(), strings.Join(on, " and on "),
		u.Target.StandsFor()[0].ID())
	e.Object, e.Next = u.ID, "Name in `primaryRef` the member that has the root, and run `bootwright apply`."
	if len(on) > 1 { // never of a root that something else places: the look for it fails then
		e.Next = "Delete the root and its applications on the wrong member. " + e.Next
	}
	return e
}

// placed puts the workloads of a group that Git can own, and the engines of its members, behind the run that places its root.
// Without this run in the same command, they stay (GROUPS-14).
func (r removals) placed() (problems fail.List) {
	for _, id := range slices.Sorted(maps.Keys(r.all)) {
		one, record := r.all[id], r.records[id]
		if r.models[id] == nil || one.Target == nil || one.Run != nil && !(workload(one.Unit) && (record.HandedOver || record.Offered)) {
			continue
		}
		for _, group := range r.models[id].Objects("ClusterGroup") {
			placing := Placing(nil, r.records, group.ID())
			if placing == "" || one.Target != group && !slices.Contains(group.StandsFor(), one.Target) {
				continue
			}
			if one.Behind = append(one.Behind, placing); r.all[placing] == nil {
				e := fail.New("groups.placed", "As long as %s places the root of %s, this root comes back and starts the workloads again, or their data is lost.", placing, group.ID())
				e.Object, e.Next = id, "Name `"+input.Short(placing)+"` too. It goes first, and leaves everything where it runs."
				problems = append(problems, e)
			}
		}
	}
	return problems
}

type removals struct {
	all     map[string]*Removal
	models  map[string]*input.Model
	records map[string]Record
}

// engine gives the removed engine on a cluster, or an empty text. After its removal nothing brings an add-on back.
func (r removals) engine(cluster string) string {
	for id, one := range r.all {
		if one.Object != nil && one.Object.Kind.Name == "GitOpsEngine" && one.Target.ID() == cluster {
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
	found, all := map[string]bool{}, holders(r.models[id], one.Object, one.Target)
	if all != nil && one.Run != nil {
		all = one.spans(r.records)
	}
	for _, holder := range all {
		if r.all[holder] == nil || r.all[holder].Object == nil { // it stays, or only its record goes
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
		var all []string
		for _, one := range target.StandsFor() {
			if !one.Built() || one.Get("spec.os.provided") != nil {
				return nil
			}
			all = append(all, one.ID())
		}
		return all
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
	g := goes(records, ids, old, false, nil)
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
	g, named := goes(records, begun, old, false, nil), map[string]bool{}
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
