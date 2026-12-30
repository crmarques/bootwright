package input

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/yamltext"
)

const (
	bindingsInvalid = "bindings.invalid"
	notDelivered    = "bindings.not-delivered"
)

// Run is one add-on on one target. A workload has a ClusterGroup as its target.
type Run struct {
	Binding *Object
	Addon   *definition.Addon
	Target  *Object
	Inputs  map[string]*Input // by the name that the add-on declares
}

// Input is the value of one input for one target.
type Input struct {
	Group  string    // `values`, `objects` or `secrets`
	Path   string    // where the binding gives it; empty for a default of the add-on
	Value  any       // of a plain value with its defaults, or the name of an object
	Object *Object   // that an input of `objects` or `secrets` names
	Inside []*Object // that a value names
	From   *Run      // instead of a value: the run that delivers it; for a workload, the first one of RunsFor
	Output string    // the output of From
}

// Objects gives every object that the input names.
func (in *Input) Objects() []*Object {
	if in.Object != nil {
		return []*Object{in.Object}
	}
	return in.Inside
}

// ID gives the name of the unit.
func (r *Run) ID() string { return UnitID(r.Binding, r.Target) }

// On says whether a cluster is the target or a member of it.
func (r *Run) On(cluster *Object) bool { return slices.Contains(r.Target.StandsFor(), cluster) }

// Primary gives the cluster that gets the content, and whose engine takes it over: the target, or of a workload the primary
// of its group (GROUPS-7, GROUPS-9).
func (r *Run) Primary() *Object { return r.Target.StandsFor()[0] }

// names gives every object that the binding names for this target, and the target itself.
func (r *Run) names() []*Object {
	all := []*Object{r.Target}
	for _, in := range r.Inputs {
		all = append(all, in.Objects()...)
	}
	return all
}

// Groups gives the groups that the run names.
func (r *Run) Groups() []*Object {
	return slices.DeleteFunc(r.names(), func(o *Object) bool { return o.Kind.Name != "ClusterGroup" })
}

// Places gives the group whose root the content of the run places, or nil (GROUPS-13).
func (r *Run) Places() *Object {
	if in := r.placed(); in != nil {
		return in.Object
	}
	return nil
}

func (r *Run) placed() *Input {
	for _, s := range r.Addon.Flow {
		if s.K8s != nil && s.K8s.PlacesRootOf != "" {
			return r.Inputs[s.K8s.PlacesRootOf]
		}
	}
	return nil
}

// Spares says whether the run can be connected again without a cluster: it only stands behind a group, and is not the primary
// (GROUPS-4).
func (r *Run) Spares(cluster string) bool {
	is := func(o *Object) bool { return o.ID() == cluster }
	return !slices.ContainsFunc(r.names(), is) && slices.ContainsFunc(r.Groups(), func(group *Object) bool {
		return slices.ContainsFunc(group.StandsFor(), is) && cluster != "KubernetesCluster/"+group.Text("spec.primaryRef")
	})
}

// Needs gives the capabilities that the add-on requires: on the target, and on the objects of its inputs.
func (r *Run) Needs() []Need {
	var needs []Need
	for _, capability := range r.Addon.Requires {
		needs = append(needs, Need{"spec.targets", capability, r.Target})
	}
	for _, declared := range r.Addon.Inputs.Objects {
		if in := r.Inputs[declared.Name]; in != nil && in.Object != nil {
			for _, capability := range declared.Requires {
				needs = append(needs, Need{in.Path, capability, in.Object})
			}
		}
	}
	return needs
}

// UnitID gives the name of the unit of an AddonBinding or a GitOpsEngine on one target.
func UnitID(o, target *Object) string { return o.ID() + " on " + target.ID() }

// Short gives the name of a unit as the operator types it: `AddonBinding/storage@west` for
// `AddonBinding/storage on KubernetesCluster/west`.
func Short(unit string) string {
	object, target, _ := strings.Cut(unit, " on ")
	if _, name, two := strings.Cut(target, "/"); two {
		return object + "@" + name
	}
	return object
}

// Input gives what the run is built from, and what its record keeps (BUILD-7, BINDINGS-36). The primary of a workload is in
// it, and WithoutPrimary takes it out of a comparison.
func (r *Run) Input() map[string]any {
	inputs, all := map[string]any{}, map[string]any{}
	schemas := map[string]*definition.Schema{}
	for _, declared := range r.Addon.Inputs.Values {
		schemas[declared.Name] = declared.Schema
	}
	for name, in := range r.Inputs {
		for _, o := range in.Objects() {
			if !o.onlyName() {
				all[o.ID()] = o.Canonical()
				described(all, o)
			}
		}
		if in.From != nil {
			inputs[name] = map[string]any{"bindingRef": in.From.Binding.Name, "outputRef": in.Output}
		} else if schema := schemas[name]; schema != nil {
			inputs[name] = schema.Canonical(in.Value)
		} else {
			inputs[name] = in.Value
		}
	}
	spec := map[string]any{"addon": r.Addon.Name, "inputs": inputs}
	if git := r.Binding.Spec["gitOps"]; git != nil {
		spec["gitOps"] = git
	}
	all[r.ID()] = spec
	if primary := r.Target.Get("spec.primaryRef"); primary != nil {
		all[r.Target.ID()] = map[string]any{"primaryRef": primary}
	}
	return all
}

// Folder gives the folder of the content in its repository (GIT: names).
func (r *Run) Folder() string {
	switch {
	case r.own():
		return r.Binding.Text("spec.gitOps.path")
	case r.Addon.Repeatable:
		return r.Addon.Name + "-" + r.Binding.Name
	}
	return r.Addon.Name
}

// Application gives the name of the application of a `k8s` step, which is also the release name of its chart.
func (r *Run) Application(step string) string {
	if r.own() {
		return r.Binding.Name
	}
	return r.Folder() + "-" + step
}

// own says whether the operator gives the content.
func (r *Run) own() bool {
	return slices.ContainsFunc(r.Addon.Flow, func(s *definition.Step) bool { return s.K8s != nil && s.K8s.Source == "repository" })
}

// Targets gives the objects of an AddonBinding or a GitOpsEngine.
func (m *Model) Targets(o *Object) []*Object {
	if o.Kind.Name == "GitOpsEngine" {
		o = m.Object("AddonBinding", o.Text("spec.addonBindingRef"))
	}
	var found []*Object
	for _, r := range m.Runs {
		if r.Binding == o {
			found = append(found, r.Target)
		}
	}
	return found
}

// RunsOn gives the runs on one target.
func (m *Model) RunsOn(target *Object) []*Run {
	return slices.DeleteFunc(slices.Clone(m.Runs), func(r *Run) bool { return r.Target != target })
}

// Run gives the run of a binding on a target, or nil.
func (m *Model) Run(binding, target *Object) *Run {
	for _, r := range m.Runs {
		if r.Binding == binding && r.Target == target {
			return r
		}
	}
	return nil
}

// RunsFor gives the runs of a binding from which a run on the target takes something: the one on the same target, or for a
// workload those on all members, the one on the primary first (GROUPS-5). It gives none when one of them is missing.
func (m *Model) RunsFor(binding, target *Object) []*Run {
	if run := m.Run(binding, target); run != nil {
		return []*Run{run}
	}
	var found []*Run
	for _, member := range target.StandsFor() {
		run := m.Run(binding, member)
		if run == nil {
			return nil
		}
		found = append(found, run)
	}
	return found
}

// Matches says whether the labels of an object fit a selector (OBJECTS: selector).
func (o *Object) Matches(selector map[string]any) bool {
	labels, _ := selector["matchLabels"].(map[string]any)
	for key, want := range labels {
		if value, ok := o.Labels[key]; !ok || value != want {
			return false
		}
	}
	for _, e := range entries(selector["matchExpressions"]) {
		key, _ := e["key"].(string)
		value, fits := o.Labels[key]
		switch e["operator"] {
		case "In":
			fits = fits && slices.Contains(texts(e["values"]), value)
		case "NotIn": // also fits an object without the label
			fits = !fits || !slices.Contains(texts(e["values"]), value)
		case "DoesNotExist":
			fits = !fits
		}
		if !fits {
			return false
		}
	}
	return true
}

// pick gives those of some objects that `names` or `selector` chooses.
func pick(from []*Object, set map[string]any) []*Object {
	return slices.DeleteFunc(slices.Clone(from), func(o *Object) bool {
		if selector, ok := set["selector"].(map[string]any); ok {
			return !o.Matches(selector)
		}
		return !slices.Contains(texts(set["names"]), o.Name)
	})
}

// bind is stage 5: it resolves each binding to its runs.
func (l *loader) bind() {
	bindings := l.Objects("AddonBinding")
	reported := map[string]bool{}
	bad := map[*Object]bool{}
	for _, o := range bindings {
		addon := l.Definitions.Addons[o.Text("spec.addon")]
		if len(addon.Problems) > 0 {
			if !reported[addon.Name] {
				l.add(addon.Problems...)
			}
			reported[addon.Name], bad[o] = true, true
			continue
		}
		b := binder{loader: l, binding: o, addon: addon}
		b.runs()
		bad[o] = b.bad
	}
	for o, bad := range bad {
		if bad {
			l.drop(o)
		}
	}
	// What one run needs of others can only be judged when all of them are known.
	if l.failed["AddonBinding"] {
		return
	}
	for _, r := range l.Runs {
		b := binder{loader: l, binding: r.Binding, addon: r.Addon}
		b.connect(r)
	}
	for _, o := range l.Objects() {
		for _, need := range o.Needs {
			if !l.failed[need.On.Kind.Name] {
				l.delivered(o, need.Path, need.Capability, need.On, nil)
			}
		}
	}
}

// delivered checks that an add-on gives a capability on a target. For a group that is a workload, or an add-on on every
// member (GROUPS-4).
func (l *loader) delivered(o *Object, path, capability string, on *Object, self *Run) {
	lacks := func(on *Object) bool {
		return !slices.ContainsFunc(l.RunsOn(on), func(r *Run) bool { return r != self && r.Addon.Provides(capability) })
	}
	var missing []string
	for _, one := range on.StandsFor() {
		if lacks(on) && lacks(one) {
			missing = append(missing, one.ID())
		}
	}
	if missing == nil {
		return
	}
	var others []string
	for _, name := range slices.Sorted(maps.Keys(l.Definitions.Addons)) {
		if l.Definitions.Addons[name].Provides(capability) {
			others = append(others, "`"+name+"`")
		}
	}
	e := o.Wrong(path, notDelivered, "no add-on delivers `%s` on `%s`", capability, strings.Join(missing, "` and `"))
	if len(others) > 0 {
		e.Next = "Bind one of these add-ons to it: " + strings.Join(others, ", ") + "."
	}
	l.add(e)
}

type binder struct {
	*loader
	binding *Object
	addon   *definition.Addon
	bad     bool
}

func (b *binder) wrong(path, format string, args ...any) {
	b.bad = true
	b.add(b.binding.Wrong(path, bindingsInvalid, format, args...))
}

// matches says whether an object is of the wanted extension, or of one that builds on it. An empty one is any.
func (l *loader) matches(o *Object, extension string) bool {
	if extension == "" || o.Extension == extension {
		return true
	}
	for _, i := range o.serving {
		if i.ExtendsFrom(l.Definitions, extension) {
			return true
		}
	}
	return false
}

// misfit gives what is not of the wanted extension: the object, or a member of the group. It is nil when all fits.
func (l *loader) misfit(o *Object, extension string) *Object {
	for _, one := range o.StandsFor() {
		if !l.matches(one, extension) {
			return one
		}
	}
	return nil
}

// choose resolves `names` or `selector`, and notes a selector that chooses nothing.
func (b *binder) choose(from []*Object, set map[string]any, path string) []*Object {
	found := pick(from, set)
	if len(found) == 0 && set["selector"] != nil {
		note := b.binding.Wrong(path+".selector", "objects.empty-selection", "the selector chooses no object")
		b.Notes = append(b.Notes, note)
	}
	return found
}

func (b *binder) runs() {
	o, addon := b.binding, b.addon
	targets, _ := o.Get("spec.targets").(map[string]any)
	kind, _ := targets["kind"].(string)
	if kind != addon.Target.Kind && !(kind == "ClusterGroup" && addon.Target.Kind == "KubernetesCluster") {
		b.wrong("spec.targets.kind", "the add-on `%s` is for a `%s`", addon.Name, addon.Target.Kind)
		return
	}
	b.git()
	selected := b.choose(b.Objects(kind), targets, "spec.targets")
	for _, target := range selected {
		if one := b.misfit(target, addon.Target.Extension); one != nil {
			b.wrong("spec.targets", "the add-on `%s` is for the extension `%s`, and `%s` does not have it", addon.Name, addon.Target.Extension, one.ID())
		}
	}
	base, _ := o.Get("spec.inputs").(map[string]any)
	first := b.block("spec.inputs", base)
	runs := map[*Object]*Run{}
	for _, target := range selected {
		runs[target] = &Run{Binding: o, Addon: addon, Target: target, Inputs: maps.Clone(first)}
	}
	for i, override := range o.list("spec.overrides") {
		at := yamltext.Item("spec.overrides", i)
		given, _ := override["inputs"].(map[string]any)
		inputs := b.block(at+".inputs", given)
		some, _ := override["targets"].(map[string]any)
		for n, name := range texts(some["names"]) {
			if !slices.ContainsFunc(selected, func(o *Object) bool { return o.Name == name }) && !b.dropped(kind, name) {
				b.wrong(yamltext.Item(at+".targets.names", n), "this binding does not select `%s/%s`", kind, name)
			}
		}
		for _, target := range b.choose(selected, some, at+".targets") {
			maps.Copy(runs[target].Inputs, inputs)
		}
	}
	b.finish(selected, runs)
	for _, target := range selected {
		for _, other := range b.Runs {
			if both := slices.IndexFunc(target.StandsFor(), other.On); both >= 0 && other.Addon == addon && other.Binding != o && !addon.Repeatable {
				b.wrong("spec.targets", "`%s` already gets the add-on `%s` from `%s`", target.StandsFor()[both].ID(), addon.Name, other.ID())
			}
		}
		b.Runs = append(b.Runs, runs[target])
	}
	slices.SortFunc(b.Runs, func(x, y *Run) int { return strings.Compare(x.ID(), y.ID()) })
}

// finish adds the defaults of the add-on and names each input that is missing.
func (b *binder) finish(selected []*Object, runs map[*Object]*Run) {
	missing := map[string][]string{}
	for _, target := range selected {
		inputs := runs[target].Inputs
		need := func(name string, required bool) {
			if inputs[name] == nil && required {
				missing[name] = append(missing[name], "`"+target.Name+"`")
			}
		}
		for _, in := range b.addon.Inputs.Values {
			if inputs[in.Name] == nil && in.Default != nil {
				inputs[in.Name] = &Input{Group: "values", Value: in.Default}
			}
			need(in.Name, in.Required)
		}
		for _, in := range b.addon.Inputs.Objects {
			need(in.Name, in.Required)
		}
		for _, in := range b.addon.Inputs.Secrets {
			need(in.Name, in.Required)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(missing)) {
		if b.bad { // a wrong input is not also a missing one
			return
		}
		if targets := missing[name]; len(targets) == len(selected) {
			b.wrong("spec.inputs", "the add-on `%s` needs the input `%s`", b.addon.Name, name)
		} else {
			b.wrong("spec.inputs", "the add-on `%s` needs the input `%s`, also for %s", b.addon.Name, name, strings.Join(targets, ", "))
		}
	}
}

// block reads one block of inputs, whether it is for some target or not.
func (b *binder) block(path string, given map[string]any) map[string]*Input {
	found := map[string]*Input{}
	for _, group := range []string{"values", "objects", "secrets", "from"} {
		members, _ := given[group].(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(members)) {
			at := yamltext.Key(path+"."+group, name)
			switch belongs := b.addon.Groups[name]; {
			case belongs == "":
				b.wrong(at, "the add-on `%s` has no such input%s", b.addon.Name, meant(name, slices.Sorted(maps.Keys(b.addon.Groups))))
			case found[name] != nil:
				b.wrong(at, "the input is given twice, also in `%s`", found[name].Path)
			case group == "from" && belongs == "objects":
				b.wrong(at, "an input of `objects` cannot come from another add-on")
			case group != "from" && belongs != group:
				b.wrong(at, "this input belongs to `%s`", belongs)
			default:
				in := &Input{Group: belongs, Path: at, Value: members[name]}
				if group == "from" {
					b.from(in, name, members[name])
				} else {
					b.input(in, name)
				}
				found[name] = in
			}
		}
	}
	return found
}

// input checks one value, object or Secret with what the add-on declares.
func (b *binder) input(in *Input, name string) {
	switch in.Group {
	case "values":
		for _, declared := range b.addon.Inputs.Values {
			if declared.Name != name {
				continue
			}
			in.Value = declared.Schema.Complete(in.Value)
			problems := declared.Schema.Check(in.Path, in.Value)
			for _, p := range problems {
				b.wrong(p.Path, "%s", p.Message)
			}
			if len(problems) == 0 {
				b.names(in, declared.Schema)
			}
		}
	case "objects":
		for _, declared := range b.addon.Inputs.Objects {
			if declared.Name == name {
				b.object(in, declared)
			}
		}
	case "secrets":
		for _, declared := range b.addon.Inputs.Secrets {
			if declared.Name != name {
				continue
			}
			if in.Object = b.Object("Secret", b.text(in)); in.Object == nil {
				return // stage 4 reported it
			}
			if kind := in.Object.Text("spec.type"); kind != declared.Type {
				b.wrong(in.Path, "`%s` has the type `%s`, and the add-on needs `%s`", in.Object.ID(), kind, declared.Type)
			} else if !sameWords(texts(in.Object.Get("spec.parts")), declared.Parts) {
				b.wrong(in.Path, "`%s` needs exactly the parts `%s`", in.Object.ID(), strings.Join(declared.Parts, "`, `"))
			} else if isIntermediate(in.Object) && !declared.Authority {
				b.wrong(in.Path, "`%s` is an authority that can sign for every name, and the add-on does not ask for one", in.Object.ID())
			} else if declared.Authority && in.Object.Get("spec.generate") != nil && !isAuthority(in.Object) {
				b.wrong(in.Path, "`%s` is no authority, and the add-on needs one: with `generate.authority: true` and `issuerRef`", in.Object.ID())
			}
		}
	}
}

// names finds the objects that fields with `x-ref` inside a value name (DEFINITIONS-39).
func (b *binder) names(in *Input, schema *definition.Schema) {
	r := referrer{loader: b.loader, object: b.binding}
	before := len(b.binding.References)
	schema.Walk(in.Path, in.Value, r.visit)
	for _, found := range b.binding.References[before:] {
		in.Inside = append(in.Inside, found.Object)
	}
	b.bad = b.bad || r.bad
}

func (b *binder) text(in *Input) string {
	text, _ := in.Value.(string)
	return text
}

func (b *binder) object(in *Input, declared *definition.ObjectInput) {
	name := b.text(in)
	if in.Object = b.Object(declared.Kind, name); in.Object == nil {
		if !b.dropped(declared.Kind, name) {
			var known []string
			for _, o := range b.Objects(declared.Kind) {
				known = append(known, o.Name)
			}
			b.bad = true
			b.add(b.binding.Wrong(in.Path, unknownReference, "there is no `%s` with the name `%s`%s", declared.Kind, name, meant(name, known)))
		}
		return
	}
	if one := b.misfit(in.Object, declared.Extension); one != nil {
		b.wrong(in.Path, "the add-on needs a `%s` of the extension `%s`, and `%s` does not have it", declared.Kind, declared.Extension, one.Name)
	}
}

// from checks that the add-on of the named binding delivers such an output. connect finds the run.
func (b *binder) from(in *Input, name string, value any) {
	given, _ := value.(map[string]any)
	in.Value = nil
	in.Output, _ = given["outputRef"].(string)
	source, _ := given["bindingRef"].(string)
	other := b.Object("AddonBinding", source)
	if other == nil {
		return
	}
	addon := b.Definitions.Addons[other.Text("spec.addon")]
	if len(addon.Problems) > 0 {
		return
	}
	output, ok := addon.Output(in.Output)
	if !ok {
		var known []string
		for _, c := range addon.Delivers {
			for _, o := range c.Outputs {
				known = append(known, o.Name)
			}
		}
		b.wrong(in.Path+".outputRef", "the add-on `%s` delivers no such output%s", addon.Name, meant(in.Output, known))
		return
	}
	wanted := definition.StepOutput{Type: "value"}
	for _, declared := range b.addon.Inputs.Secrets {
		if declared.Name == name {
			wanted = definition.StepOutput{Type: declared.Type, Parts: declared.Parts}
		}
	}
	if output.Type != wanted.Type || !sameWords(output.Parts, wanted.Parts) {
		b.wrong(in.Path+".outputRef", "the output is of the type `%s`, and the input needs `%s` with the same parts", output.Type, wanted.Type)
	}
	in.From = &Run{Binding: other}
}

func sameWords(a, b []string) bool {
	return reflect.DeepEqual(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// git checks the block `gitOps` against the steps of the add-on.
func (b *binder) git() {
	o := b.binding
	own := (&Run{Addon: b.addon}).own()
	path := o.Text("spec.gitOps.path")
	switch {
	case own && path == "":
		b.wrong("spec.gitOps.path", "the add-on `%s` takes the content of a folder in a repository: name it here", b.addon.Name)
	case o.Get("spec.gitOps") == nil:
	case !b.addon.GoesToGit():
		b.wrong("spec.gitOps", "nothing of the add-on `%s` goes to Git", b.addon.Name)
	case !own && path != "":
		b.wrong("spec.gitOps.path", "only an add-on with content of the operator has a `path`")
	case path == "" && o.Get("spec.gitOps.perCluster") == true:
		b.wrong("spec.gitOps.perCluster", "`perCluster` needs `path`")
	}
}

// connect finds the runs that one run needs.
func (b *binder) connect(r *Run) {
	whom := "`" + r.Target.ID() + "`"
	if r.Target.Kind.Name == "ClusterGroup" {
		whom += " or each of its members"
	}
	for _, name := range slices.Sorted(maps.Keys(r.Inputs)) {
		in := r.Inputs[name]
		if in.From == nil {
			continue
		}
		runs := b.RunsFor(in.From.Binding, r.Target)
		if len(runs) == 0 {
			b.wrong(in.Path+".bindingRef", "`%s` does not select %s", in.From.Binding.ID(), whom)
			continue
		}
		linked := *in // the block is shared by several targets
		linked.From = runs[0]
		r.Inputs[name] = &linked
	}
	for i, name := range texts(r.Binding.Get("spec.dependsOn")) {
		if other := b.Object("AddonBinding", name); len(b.RunsFor(other, r.Target)) == 0 {
			b.wrong(yamltext.Item("spec.dependsOn", i), "`%s` does not select %s", other.ID(), whom)
		}
	}
	for _, need := range r.Needs() {
		b.delivered(r.Binding, need.Path, need.Capability, need.On, r)
	}
}

// Changes compares the input of a unit with the one in its record (BUILD-6).
func Changes(recorded, present map[string]any) []Change {
	all := maps.Clone(recorded)
	maps.Copy(all, present)
	var found []Change
	for _, id := range slices.Sorted(maps.Keys(all)) {
		for _, d := range definition.Differences("spec", recorded[id], present[id]) {
			found = append(found, Change{id, d})
		}
	}
	return found
}

// WithoutPrimary leaves out that the group of a workload has another primary. That does not count once Git owns the
// workload (GROUPS-6).
func WithoutPrimary(changes []Change) []Change {
	return slices.DeleteFunc(changes, func(c Change) bool { return strings.HasPrefix(c.Object, "ClusterGroup/") })
}

// Change is a field of an object that is a part of the input of a unit.
type Change struct {
	Object string `json:"object"`
	definition.Difference
}
