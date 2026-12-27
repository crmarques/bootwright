package input

import (
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// Object is one checked object of the input with every default filled in.
type Object struct {
	Kind   *definition.Kind
	Name   string
	Labels map[string]string
	Spec   map[string]any

	Extension  string // the product that it names itself, also when others run it
	References []Reference
	Needs      []Need

	schema      *definition.Schema // of Spec, with the settings of its implementations
	serving     map[string]*definition.Implementation
	doc         *yamltext.Document
	index       int // of the document in its file
	from        map[string]definition.Source
	environment *Object // whose `spec.defaults` gave values
}

// Reference is one field that names another object, or an entry of a list in one.
type Reference struct {
	Path      string  // the field, for example `spec.nodes[0].machineRef`
	Object    *Object // what it names, or what holds the entry
	Entry     string  // the key of the entry; empty for a whole object
	Order     bool    // a unit waits for the object
	Exclusive bool    // units with the same object here run one after the other
}

// Need is a capability that an add-on must deliver on an object first.
type Need struct {
	Path       string
	Capability string
	On         *Object
}

// ID gives `Kind/name`.
func (o *Object) ID() string { return o.Kind.Name + "/" + o.Name }

// Built says whether the object itself is a unit of work. Those of AddonBinding and GitOpsEngine are Runs.
func (o *Object) Built() bool {
	return o.Kind.Built == "always" || o.Kind.Built == "managed" && o.Spec["managed"] == true
}

// Implementation gives what serves the object for an interface, or nil. An object of others has one only when it
// names its extension.
func (o *Object) Implementation(service string) *definition.Implementation { return o.serving[service] }

// Get gives the value at a path such as `spec.network.addresses[name=main].address`, or nil.
func (o *Object) Get(path string) any {
	rest, ok := strings.CutPrefix(path, "spec.")
	if !ok {
		return nil
	}
	value, _ := yamltext.Lookup(o.Spec, rest)
	return value
}

// Text is Get for a text. Anything else gives an empty one.
func (o *Object) Text(path string) string {
	text, _ := o.Get(path).(string)
	return text
}

// Canonical gives a value of this object in the form that is compared (definition.Schema.Canonical).
func (o *Object) Canonical() map[string]any {
	form, _ := o.schema.Canonical(o.Spec).(map[string]any)
	return form
}

// Differences compares a real value with the declared one at a path. The path comes from the implementation, for
// example out of `declared` of `read`.
func (o *Object) Differences(path string, real any) []definition.Difference {
	steps, err := yamltext.Split(o.position(path))
	if err != nil || len(steps) < 2 || steps[0].Key != "spec" {
		return []definition.Difference{{Path: path, New: real}}
	}
	schema := o.schema
	var value any = o.Spec
	for i := 1; i < len(steps); i++ {
		schema = schema.Inside(value, steps[i])
		value, _ = yamltext.Lookup(value, yamltext.Join("", steps[i]))
	}
	return definition.Differences(path, schema.Canonical(value), schema.Canonical(real))
}

// Origin is where a value of an object comes from.
type Origin struct {
	Source   definition.Source
	File     string // empty for a value of the definition
	Document int    // the index of the document in the file
	Path     string // of the value in that document
	Line     int
}

// Origin gives the place of a value, or of the nearest one around it.
func (o *Object) Origin(path string) Origin {
	path = o.position(path)
	for at := path; at != ""; at = parent(at) {
		switch o.from[at] {
		case definition.FromDefinition:
			return Origin{Source: definition.FromDefinition, Path: path}
		case definition.FromDefaults:
			origin := o.environment.declared("spec.defaults." + o.Kind.Name + strings.TrimPrefix(path, "spec"))
			origin.Source = definition.FromDefaults
			return origin
		}
	}
	return o.declared(path)
}

func (o *Object) declared(path string) Origin {
	return Origin{File: o.doc.File, Document: o.index, Path: path, Line: o.doc.Root.Place(path)}
}

// position turns the keys of list entries in a path into positions, as far as the path leads somewhere.
func (o *Object) position(path string) string {
	steps, err := yamltext.Split(path)
	if err != nil {
		return path
	}
	var value any = map[string]any{"spec": o.Spec}
	for i, s := range steps {
		if items, ok := value.([]any); ok && s.Match != nil {
			for n, item := range items {
				if _, ok := yamltext.Lookup([]any{item}, yamltext.Join("", s)); ok {
					steps[i] = yamltext.Step{List: true, Index: n}
					break
				}
			}
		}
		if value, _ = yamltext.Lookup(value, yamltext.Join("", steps[i])); value == nil {
			break
		}
	}
	return yamltext.Join("", steps...)
}

func parent(path string) string {
	steps, err := yamltext.Split(path)
	if err != nil || len(steps) == 0 {
		return ""
	}
	return yamltext.Join("", steps[:len(steps)-1]...)
}

// Wrong gives a finding about a field of the object, with the place where its value comes from.
func (o *Object) Wrong(path, code, format string, args ...any) *fail.Error {
	e := fail.New(code, format, args...)
	origin := o.Origin(path)
	if origin.Source == definition.FromDefinition {
		origin = o.declared(path)
	}
	if origin.Source == definition.FromDefaults {
		e.Detail = append(e.Detail, "The value comes from `"+origin.Path+"` of the Environment.")
	}
	e.Object, e.Path, e.File, e.Line = o.ID(), path, origin.File, origin.Line
	return e
}

// Model is a whole input that passed every check.
type Model struct {
	Definitions *definition.Set
	Environment *Object
	Runs        []*Run    // every add-on on every target, in the order of their ids
	Notes       fail.List // what an operator should know, and no error

	objects map[string]*Object
	failed  map[string]bool // the kinds of which an object did not pass an earlier stage
	names   map[string]bool // `Kind/name` of every declared object, also of one that failed
}

// Object gives an object by kind and name, or nil.
func (m *Model) Object(kind, name string) *Object { return m.objects[kind+"/"+name] }

// Objects gives the objects of some kinds, or of all, ordered by kind and name.
func (m *Model) Objects(kinds ...string) []*Object {
	var found []*Object
	for _, o := range m.objects {
		if len(kinds) == 0 || slices.Contains(kinds, o.Kind.Name) {
			found = append(found, o)
		}
	}
	slices.SortFunc(found, func(a, b *Object) int { return strings.Compare(a.ID(), b.ID()) })
	return found
}

// Domain gives the DNS domain of a cluster (ENVIRONMENT-3).
func (m *Model) Domain(cluster *Object) string { return cluster.Name + "." + m.zone("clusters") }

// HostName gives the full DNS name of a Machine (ENVIRONMENT-2).
func (m *Model) HostName(machine *Object) string {
	if name := machine.Text("spec.network.contacts[name=fqdn].address"); name != "" {
		return name
	}
	return machine.Name + "." + m.zone("machines")
}

func (m *Model) zone(name string) string {
	if zone := m.Environment.Text("spec.domains." + name); zone != "" {
		return zone
	}
	return m.Environment.Text("spec.domains.base")
}

// Input gives what a unit is built from, and what its record keeps (BUILD-7): its canonical `spec`, and that of
// each object that only describes something and that it names, directly or through another such object.
func (m *Model) Input(o *Object) map[string]any {
	return described(map[string]any{o.ID(): o.Canonical()}, o)
}

func described(input map[string]any, from *Object) map[string]any {
	for _, r := range from.References {
		if to := r.Object; r.Entry == "" && !to.onlyName() && input[to.ID()] == nil {
			input[to.ID()] = to.Canonical()
			described(input, to)
		}
	}
	return input
}

// onlyName says whether the input of a unit that names the object has only its name: a unit has an input of its own, and a
// group can change (GROUPS-6).
func (o *Object) onlyName() bool {
	return o.Built() || o.Kind.Built == "perTarget" || o.Kind.Name == "ClusterGroup"
}

// StandsFor gives the members of a ClusterGroup, the primary first, and else the object itself (GROUPS-4). So the first
// one is where the content and the programs of a run go.
func (o *Object) StandsFor() []*Object {
	if o.Kind.Name != "ClusterGroup" {
		return []*Object{o}
	}
	var members []*Object
	for _, r := range o.References {
		switch {
		case !strings.HasPrefix(r.Path, "spec.clusterRefs["):
		case r.Object == o.refers("spec.primaryRef"):
			members = slices.Insert(members, 0, r.Object)
		default:
			members = append(members, r.Object)
		}
	}
	return members
}

// list gives the entries at a path as maps.
func (o *Object) list(path string) []map[string]any {
	return entries(o.Get(path))
}

func entries(value any) []map[string]any {
	items, _ := value.([]any)
	var found []map[string]any
	for _, item := range items {
		entry, _ := item.(map[string]any)
		found = append(found, entry)
	}
	return found
}

func texts(value any) []string {
	items, _ := value.([]any)
	var found []string
	for _, item := range items {
		if text, ok := item.(string); ok {
			found = append(found, text)
		}
	}
	return found
}
