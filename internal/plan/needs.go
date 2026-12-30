package plan

import (
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
)

// needs finds what one unit waits for. There is one function for each row of the table "Order" in build.md.
type needs struct {
	model   *input.Model
	givers  map[*input.Object]string // by Secret: the unit whose product gives its value
	unit    *Unit
	found   map[string]bool
	visited map[*input.Object]bool // the objects without a unit that were followed
}

// work fills in Needs, Awaits, After and Secrets.
func (n *needs) work() {
	n.found, n.visited = map[string]bool{}, map[*input.Object]bool{}
	if n.unit.Run != nil {
		n.binding(n.unit.Run)
	} else {
		n.fields(n.unit.Object)
		n.capabilities(n.unit.Object.Needs)
	}
	n.handOver()
	n.unit.Needs = slices.Sorted(maps.Keys(n.found))
	for _, o := range n.model.Objects("Secret") {
		if n.visited[o] {
			n.unit.Secrets = append(n.unit.Secrets, Value{o, n.givers[o]})
		}
	}
}

func (n *needs) add(id string) {
	if id != "" && id != n.unit.ID {
		n.found[id] = true
	}
}

// fields follows each field with `x-ref`.
func (n *needs) fields(o *input.Object) {
	for _, r := range o.References {
		if r.Order && r.Entry == "" {
			n.object(r.Object)
		}
	}
}

// object adds the unit of an object. One that only describes something stands for what it needs itself. For a Secret
// that is the unit whose product gives its value.
func (n *needs) object(o *input.Object) {
	switch {
	case o.Kind.Name == "AddonBinding":
		targets := []*input.Object{n.unit.Target}
		if n.unit.Target == nil {
			targets = n.model.Targets(o)
		}
		for _, target := range targets {
			n.runs(o, target)
		}
	case o.Built():
		n.add(o.ID())
	case !n.visited[o]:
		n.visited[o] = true
		if o.Kind.Built == "managed" { // others run it, and a record holds its identity
			n.add(o.ID())
		}
		n.add(n.givers[o])
		n.fields(o)
		n.capabilities(o.Needs)
	}
}

// runs adds those of a binding for a target: for a workload, those on all members (GROUPS-5).
func (n *needs) runs(binding, target *input.Object) {
	for _, run := range n.model.RunsFor(binding, target) {
		n.add(run.ID())
	}
}

// capabilities follows each field with `x-capability-on`, and `requires`. For a group, every add-on that delivers the
// capability on it or on a member counts (GROUPS-4).
func (n *needs) capabilities(needs []input.Need) {
	for _, need := range needs {
		for _, run := range n.model.Runs {
			if run.Addon.Provides(need.Capability) && (run.Target == need.On || slices.Contains(need.On.StandsFor(), run.Target)) {
				n.add(run.ID())
			}
		}
	}
}

// binding follows the target, the inputs and `dependsOn` of a binding, and what its add-on requires.
func (n *needs) binding(run *input.Run) {
	n.object(run.Target)
	for _, in := range run.Inputs {
		if in.From != nil {
			n.runs(in.From.Binding, run.Target)
		}
		for _, o := range in.Objects() {
			n.object(o)
		}
	}
	others, _ := run.Binding.Get("spec.dependsOn").([]any)
	for _, name := range others {
		n.object(n.model.Object("AddonBinding", name.(string)))
	}
	n.capabilities(run.Needs())
	if group := run.Places(); group != nil {
		for _, workload := range n.model.RunsOn(group) {
			n.add(workload.ID())
		}
	}
}

// handOver is the order at the end: every add-on, then every repository, then the engines. An engine cannot stand without
// the repositories that its applications read, and it waits until every add-on of its cluster is done. What failed on
// another cluster holds up nothing. A workload counts on every member, which may have to take it over (GROUPS-9). What places
// the root of their group counts there too (GROUPS-13). That a GitServer waits for its add-on comes from its field.
func (n *needs) handOver() {
	u := n.unit
	switch u.Object.Kind.Name {
	case "GitRepository":
		for _, run := range n.model.Runs {
			if run.Target.StandsFor()[0].Kind.Name == "KubernetesCluster" {
				u.After = append(u.After, run.ID())
			}
		}
	case "GitOpsEngine":
		for _, run := range n.model.Runs {
			if group := run.Places(); group != nil && slices.Contains(group.StandsFor(), u.Target) {
				u.Awaits = append(u.Awaits, run.ID())
			}
			if !run.On(u.Target) {
				continue
			}
			u.Awaits = append(u.Awaits, run.ID())
			if repository := Repository(n.model, run); repository != nil {
				n.object(repository)
			}
		}
		for _, o := range n.model.Objects("GitRepository") {
			u.After = append(u.After, o.ID())
		}
	}
}

// Repository gives the GitRepository that gets the content of a run, or nil.
func Repository(m *input.Model, run *input.Run) *input.Object {
	return m.Object("GitRepository", run.Binding.Text("spec.gitOps.repositoryRef"))
}

// givers says which unit gives the value of a Secret: the one whose implementation names it in `produces`.
func givers(m *input.Model) map[*input.Object]string {
	found := map[*input.Object]string{}
	for _, o := range m.Objects() {
		for _, service := range o.Kind.ServedBy {
			i := o.Implementation(service.Interface)
			if i == nil || !o.Built() {
				continue
			}
			for _, product := range i.Produces {
				if secret := m.Object("Secret", o.Text(product.Into)); secret != nil {
					found[secret] = o.ID()
				}
			}
		}
	}
	return found
}

// ordered puts each unit behind the ones that it waits for, and beside that by name. It names each circle.
func ordered(units map[string]*Unit, waits func(*Unit) []string) ([]*Unit, error) {
	var order []*Unit
	var circles fail.List
	var path []string // each one waits for the next
	visited := map[string]bool{}
	var visit func(id string)
	visit = func(id string) {
		if at := slices.Index(path, id); at >= 0 {
			circles = append(circles, circle(path[at:]))
			return
		}
		if units[id] == nil || visited[id] {
			return
		}
		visited[id] = true
		path = append(path, id)
		for _, other := range waits(units[id]) {
			visit(other)
		}
		path = path[:len(path)-1]
		order = append(order, units[id])
	}
	for _, id := range slices.Sorted(maps.Keys(units)) {
		visit(id)
	}
	return order, circles.Err()
}

func circle(units []string) *fail.Error {
	e := fail.New("build.circle", "%d units wait for each other, so none of them can be the first", len(units))
	e.Object = units[0]
	for i, id := range units {
		e.Detail = append(e.Detail, id+" waits for "+units[(i+1)%len(units)])
	}
	e.Next = "Remove one of these needs from the input."
	return e
}
