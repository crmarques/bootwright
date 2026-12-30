package plan

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
)

// Unit is what one record is about.
type Unit struct {
	ID     string // `Machine/store-01`, `AddonBinding/storage on KubernetesCluster/west`
	Object *input.Object
	Target *input.Object // of an add-on or an engine
	Run    *input.Run    // of an add-on

	// Needs are the units that must stand before and while this one stands. A cluster that others run is among them,
	// although it is no unit: its record holds its identity (CLUSTERS-27).
	Needs     []string
	Awaits    []string // the units that must be done before, but can go later (HANDOVER-1)
	After     []string // the units that must have ended before, also when they failed (HANDOVER-2)
	Exclusive []string // the objects that no other unit uses at the same time (BUILD-10)
	Secrets   []Value  // the Secrets whose value it needs

	Input  map[string]any // what it is built from (BUILD-7)
	Digest string
	Action Action
	New    []string     // the needs that are new for a unit with the action Connect, or Complete
	Loses  []string     // what is lost for good by this command, for the question (SAFETY-86)
	Gets   []*input.Run // the finished runs whose content a repository or an engine can get now
}

// Value is a Secret that a unit needs.
type Value struct {
	Secret *input.Object
	From   string // the unit whose product gives the value, or empty
}

// Action says what `apply` does with a unit.
type Action string

const (
	Build    Action = "build"    // it has no record
	Restart  Action = "restart"  // its last try did not end well
	Complete Action = "complete" // the same, but `read` finds that nothing is missing: it is not built again (BUILD-19)
	Extend   Action = "extend"   // it is done, and gets what a new add-on needs (BUILD-20)
	Connect  Action = "connect"  // it is done, and what it needs is new, so its links are made once more (BUILD-21)
	Skip     Action = "skip"     // it is done
)

// Record is what the record of a unit says, as far as it counts here.
type Record struct {
	Done       bool
	Commit     string // the input that it was built from, or that `capture` proved since
	Digest     string // of this input
	Needs      []string
	Removing   bool   // its removal has begun
	HandedOver bool   // Git owns it
	Offered    bool   // an engine that was not finished can have it already
	Made       string // another one for each try, and for each time that it was connected again
	// Of each unit that it needs, what Made was when this one ended well, or was captured with it. And what Groups gave.
	Uses   map[string]string
	On     []string // the clusters on which a workload has something, also one that has left its group
	Places string   // the group whose root its content places
}

// Old gives the input of a former commit. The caller remembers what it loaded.
type Old func(commit string) (*input.Model, error)

// Plan is what `apply` does.
type Plan struct {
	Units      []*Unit           // each one behind those that it waits for
	Undeclared []string          // units with a record that the input does not declare (BUILD-8)
	Digests    map[string]string // of every declared unit, also when `--only` leaves it out
}

// Make compares the units of an input with the records.
func Make(m *input.Model, records map[string]Record, old Old) (*Plan, error) {
	units, err := order(m)
	if err != nil {
		return nil, err
	}
	p := &Plan{Units: units, Digests: map[string]string{}}
	var locked fail.List
	inUse, connects := usedByGit(records), Connects(records, m)
	for _, u := range units {
		p.Digests[u.ID] = u.Digest
		r, known := records[u.ID]
		switch {
		case !known:
			u.Action = Build
		case !r.Done:
			u.Action = Restart
		default:
			u.Action, p.Digests[u.ID] = Skip, r.Digest // without a difference, only the definitions can be others (CONTEXT-11)
			if u.New = connects[u.ID]; u.New != nil {
				u.Action = Connect
			}
		}
		if known && (r.Done || inUse[u.ID]) {
			locked = append(locked, lock(u, r, records, old)...)
		}
		if !r.Done {
			u.Loses = lostByBuild(m, u.Object)
			locked = append(locked, taken(m, u, records, false)...)
			if u.Action == Restart {
				locked = append(locked, u.earlier(m, records, old)...)
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(records)) {
		if _, declared := p.Digests[id]; declared {
			continue
		}
		o := Object(m, id)
		if o == nil {
			p.Undeclared = append(p.Undeclared, id)
		} else if len(records[id].Needs) > 0 { // Bootwright built this cluster, and now others are said to run it
			locked = append(locked, lock(&Unit{ID: id, Input: m.Input(o)}, records[id], records, old)...)
		}
	}
	together(locked, records)
	p.extend(m, records)
	return p, locked.Err()
}

// Order is stage 8 of INPUT-8: the needs form no circle (BUILD-3).
func Order(m *input.Model) fail.List {
	_, err := order(m)
	return fail.All(err)
}

func order(m *input.Model) ([]*Unit, error) {
	units := map[string]*Unit{}
	add := func(u *Unit) { units[u.ID] = u }
	for _, o := range m.Objects() {
		if o.Built() {
			add(newUnit(m, o, nil))
		} else if o.Kind.Built == "perTarget" {
			for _, target := range m.Targets(o) {
				add(newUnit(m, o, target))
			}
		}
	}
	givers := givers(m)
	for _, u := range units {
		n := needs{model: m, givers: givers, unit: u}
		n.work()
	}
	return ordered(units, func(u *Unit) []string { return slices.Concat(u.Needs, u.Awaits, u.After) })
}

func newUnit(m *input.Model, o, target *input.Object) *Unit {
	u := &Unit{ID: o.ID(), Object: o, Target: target, Input: m.Input(o)}
	if target != nil {
		u.ID = input.UnitID(o, target)
		if u.Run = m.Run(o, target); u.Run != nil {
			u.Input = u.Run.Input()
		}
	}
	if o.Kind.Name == "Machine" && !Physical(o) {
		if spread := Spread(m, o); spread["enforcement"] == "required" { // its cluster says it (BUILD-7)
			u.Input["the spread of "+u.ID] = spread
		}
	}
	u.Digest = definition.Digest(u.Input)
	for _, r := range o.References {
		if r.Exclusive {
			u.Exclusive = append(u.Exclusive, r.Object.ID())
		}
	}
	return u
}

// Find gives a unit of an input by its name, without what it needs. It gives nil when the input has no such unit.
func Find(m *input.Model, id string) *Unit {
	name, on, two := strings.Cut(id, " on ")
	o, target := Object(m, name), Object(m, on)
	if o == nil || two != (o.Kind.Built == "perTarget") || !two && !o.Built() || two && !slices.Contains(m.Targets(o), target) {
		return nil
	}
	return newUnit(m, o, target)
}

// Object gives an object by its id, or nil.
func Object(m *input.Model, id string) *input.Object {
	kind, name, _ := strings.Cut(id, "/")
	return m.Object(kind, name)
}

// taken refuses to build or to remove a cluster with a machine that the record of another cluster names (CLUSTERS-37). The
// removal of one would switch the machine off for the other.
func taken(m *input.Model, u *Unit, records map[string]Record, removed bool) fail.List {
	var found fail.List
	for _, other := range slices.Sorted(maps.Keys(records)) {
		if kind, _, _ := strings.Cut(other, "/"); other == u.ID || kind != "KubernetesCluster" && kind != "StorageCluster" {
			continue
		}
		var both []string
		for _, member := range Members(m, u.Object) {
			if slices.Contains(records[other].Needs, member.ID()) {
				both = append(both, member.ID())
			}
		}
		if both != nil {
			e := fail.New("clusters.machine-taken", "the record of %s names %s", other, strings.Join(both, ", "))
			e.Object = u.ID
			e.Next = "When only the name of the cluster changed, take the old name back. When nobody needs " + other +
				", first run `bootwright destroy --name " + other + "`. Else use other machines."
			if removed {
				e.Next = "When both clusters run, `bootwright capture` corrects their records. Else run `bootwright forget --name` with the one " +
					"that failed or is gone: this removes nothing."
			}
			found = append(found, e)
		}
	}
	return found
}

// usedByGit names each engine that owns a run, and the repositories that it reads. They stay locked also when their last
// try failed (BUILD-6).
func usedByGit(records map[string]Record) map[string]bool {
	used := map[string]bool{}
	for run, r := range records {
		_, target, _ := strings.Cut(run, " on ")
		for id, engine := range records {
			_, on, _ := strings.Cut(id, " on ")
			// The needs of a workload name the members of its time.
			member := strings.HasPrefix(target, "ClusterGroup/") && slices.Contains(r.Needs, on)
			if !r.HandedOver || r.Offered || !strings.HasPrefix(id, "GitOpsEngine/") || on != target && !member {
				continue
			}
			used[id] = true
			for _, need := range engine.Needs {
				if strings.HasPrefix(need, "GitRepository/") {
					used[need] = true
				}
			}
		}
	}
	return used
}

// lock refuses an input that is not the one of a finished unit (BUILD-6).
func lock(u *Unit, r Record, records map[string]Record, old Old) fail.List {
	if r.Digest == u.Digest {
		return nil
	}
	e := fail.New("build.locked", "it stands, and its input is not the one that it was built from any more")
	e.Object = u.ID
	e.Next = "Take the old values back. Or change the real thing with the tools of its vendor and run `bootwright capture`. " +
		"Only when nobody needs it and its data, " + anew(input.Short(u.ID))
	if r.Offered && !r.HandedOver { // `destroy` refuses it (DESTROY-84)
		e.Next = "Take the old values back. Then run `bootwright apply`: the engine of its cluster was not finished, and can have this add-on already. " +
			"After that, make the change in Git, or move a workload with the tools of its vendor. " +
			"When this `apply` cannot end with the old values, change them in Git first, run `bootwright capture`, then `bootwright apply`. " +
			"When its cluster is lost, run `bootwright forget` for this cluster instead."
	}
	before, err := old(r.Commit)
	if err != nil {
		e.Detail = []string{"This version of Bootwright cannot read the input of the commit " + r.Commit + ": " + err.Error()}
		return fail.List{e}
	}
	if e.Detail = u.Changes(before, r.HandedOver); e.Detail == nil { // only the definitions of this version differ
		return nil
	}
	return fail.List{e}
}

func anew(units string) string {
	return "run `bootwright destroy --name " + units + "`, then `bootwright apply`."
}

// together names all locked machines of a cluster that is not finished in one command: they only go with the cluster.
func together(locked fail.List, records map[string]Record) {
	members := map[string]fail.List{}
	for _, e := range locked {
		if cluster := unfinished(records, e.Object); cluster != "" && e.Code == "build.locked" {
			members[cluster] = append(members[cluster], e)
		}
	}
	for cluster, all := range members {
		units := input.Short(cluster)
		for _, e := range all {
			units += "," + input.Short(e.Object)
		}
		for _, e := range all {
			e.Next = "Take the old values back. Or, only when nobody needs its cluster, which Bootwright did not see finished, build them anew: " + anew(units)
		}
	}
}

// unfinished gives the cluster of which a machine is a member, when its record is not finished. Else it gives nothing.
func unfinished(records map[string]Record, id string) string {
	for cluster, r := range records { // a machine is a member of one cluster (CLUSTERS-1)
		if strings.HasPrefix(id, "Machine/") && strings.HasPrefix(cluster, "KubernetesCluster/") && !r.Done && slices.Contains(r.Needs, id) {
			return cluster
		}
	}
	return ""
}

// Changes names each field in which the input of the unit is not the one that a former input has for it. inGit says that Git
// owns the unit.
func (u *Unit) Changes(before *input.Model, inGit bool) (lines []string) {
	recorded := map[string]any{}
	if former := Find(before, u.ID); former != nil {
		recorded = former.Input
	}
	changes := input.Changes(recorded, u.Input)
	if inGit {
		changes = input.WithoutPrimary(changes)
	}
	for _, c := range changes {
		lines = append(lines, fmt.Sprintf("%s %s: it was %s and is %s", c.Object, c.Path, text(c.Old), text(c.New)))
	}
	return lines
}

// Was gives the unit as a former input has it, or nil. It is u itself when only the primary of a group that Git owns is
// another one (GROUPS-6).
func (u *Unit) Was(before *input.Model, inGit bool) *Unit {
	if inGit && u.Changes(before, inGit) == nil {
		return u
	}
	return Find(before, u.ID)
}

func text(value any) string {
	if value == nil {
		return "not set"
	}
	if s, ok := value.(string); ok {
		return "`" + s + "`"
	}
	form, _ := json.Marshal(value)
	return "`" + string(form) + "`"
}

// extend lets a repository and an engine run again for each add-on whose content is not handed over yet (GIT-95,
// ENGINE-72). One that is new can need the content of every add-on, also of one that Git owns already (GIT-90). The engine
// of each member also runs for a workload whose repository it does not read yet (GROUPS-9).
func (p *Plan) extend(m *input.Model, records map[string]Record) {
	for _, run := range m.Runs {
		r, repository := records[run.ID()], Repository(m, run)
		if repository == nil {
			continue
		}
		for _, u := range p.Units {
			engine := u.Object.Kind.Name == "GitOpsEngine" && run.On(u.Target)
			anew := u.Action != Skip && u.Action != Extend || engine && run.Target != u.Target && records[u.ID].Uses[repository.ID()] == ""
			if u.Object != repository && !engine || r.Done && r.HandedOver && !r.Offered && !anew {
				continue
			}
			if u.Action == Skip {
				u.Action = Extend
			}
			if r.Done {
				u.Gets = append(u.Gets, run)
			}
		}
	}
}

// Only keeps the named units and what must be done before them (BUILD-5).
func (p *Plan) Only(ids []string) {
	keep := map[string]bool{}
	for _, id := range ids {
		keep[id] = true
	}
	for _, u := range slices.Backward(p.Units) {
		if keep[u.ID] {
			for _, id := range slices.Concat(u.Must(), u.Awaits) {
				keep[id] = true
			}
		}
	}
	p.Units = slices.DeleteFunc(p.Units, func(u *Unit) bool { return !keep[u.ID] })
}
