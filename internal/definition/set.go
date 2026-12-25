package definition

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// Set is every definition of the build, with the add-ons of an operator.
type Set struct {
	Kinds      map[string]*Kind
	Interfaces map[string]*Interface
	Extensions map[string]*Extension
	Addons     map[string]*Addon
	Calls      map[string]*Schema // the shapes of `call.yaml`, for example `Result`
}

// Kind is one kind of the API.
type Kind struct {
	Name        string    `json:"-"`
	Version     string    `json:"version"`
	Description string    `json:"description"`
	Location    string    `json:"location"` // `input` or `definition`
	Built       string    `json:"built"`    // `always`, `managed`, `perTarget` or `never`
	ServedBy    []Service `json:"servedBy"`
	MemberOf    string    `json:"memberOf"`
	Facts       []Fact    `json:"facts"`
	Schema      *Schema   `json:"-"` // of `spec`. For an object with an extension, use SchemaFor.
}

// Service is one way in which an object of a kind finds its implementation.
type Service struct {
	Interface string `json:"interface"`
	From      string `json:"from"` // the reference below `spec` to the object that names the extension
}

// Fact is a value that others can read from a finished object.
type Fact struct {
	Kind        string `json:"kind"` // only in an implementation
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

// Interface is what the core can ask an extension for.
type Interface struct {
	Name        string       `json:"-"`
	Version     int          `json:"version"`
	Description string       `json:"description"`
	Operations  []*Operation `json:"operations"`
}

// Operation is one operation of an interface.
type Operation struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Pure        bool               `json:"pure"`
	Optional    bool               `json:"optional"`
	Inputs      map[string]*Schema `json:"-"`
	Outputs     map[string]*Schema `json:"-"`
}

// Operation gives an operation by its name, or nil.
func (i *Interface) Operation(name string) *Operation {
	for _, o := range i.Operations {
		if o.Name == name {
			return o
		}
	}
	return nil
}

// Extension is one product.
type Extension struct {
	Name            string                     `json:"-"`
	Description     string                     `json:"description"`
	Words           []string                   `json:"words"`
	Implementations map[string]*Implementation `json:"-"` // by interface
}

// Implementation is what an extension has for one interface, with everything that it takes over from the one that it
// extends.
type Implementation struct {
	Extension    string             `json:"-"`
	Interface    string             `json:"-"`
	Folders      []string           `json:"-"` // of the implementation, then of each one that it extends
	Extends      string             `json:"extends"`
	Kinds        []string           `json:"kinds"`
	Config       map[string]*Schema `json:"-"` // by place, for example `BareMetalHost.spec.config`
	Facts        []Fact             `json:"facts"`
	Physical     bool               `json:"physical"`
	MediaBy      string             `json:"mediaBy"`
	FieldManager string             `json:"fieldManager"`
	Tools        []Tool             `json:"tools"`
	Produces     []Product          `json:"produces"`
	Keeps        []string           `json:"keeps"`
	Repeatable   bool               `json:"repeatable"`
	Reads        []string           `json:"reads"`
	Limits       map[string]string  `json:"limits"` // by operation, for example `30m`

	at place
}

// Tool is a program that an implementation calls on the controller.
type Tool struct {
	Name        string `json:"name"`
	Package     string `json:"package"`
	URL         string `json:"url"`
	VersionFrom string `json:"versionFrom"`
	FIPS        bool   `json:"fips"` // only for an object with FIPS (CONTROLLER-25)
	Signature   *struct {
		List      string `json:"list"`
		Signature string `json:"signature"`
	} `json:"signature"`
}

// Product is a secret value that `create` gives.
type Product struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Into string `json:"into"`
}

// ExtendsFrom says whether this implementation is that of the extension, or builds on it (OBJECTS-36).
func (i *Implementation) ExtendsFrom(set *Set, extension string) bool {
	for i != nil {
		if i.Extension == extension {
			return true
		}
		e := set.Extensions[i.Extends]
		if e == nil {
			return false
		}
		i = e.Implementations[i.Interface]
	}
	return false
}

// SchemaFor gives the schema of `spec` with the settings of the implementations in place of `config`.
func (k *Kind) SchemaFor(implementations ...*Implementation) *Schema {
	return k.Schema.bind(k.Name+".spec", func(at string) *Schema {
		for _, i := range implementations {
			if i != nil && i.Config[at] != nil {
				return i.Config[at]
			}
		}
		return nil
	})
}

// Load reads the definitions of the build, and the folder `addons/` of an operator when own is not nil. Everything
// is checked: a definition that is wrong gives an error. Only a wrong add-on of the operator gives none, because
// nobody may use it: its Problems say what is wrong.
func Load(build, own fs.FS) (*Set, error) {
	l := loader{
		build:    build,
		compiler: compiler{shapes: map[string]*shape{}},
		set: &Set{Kinds: map[string]*Kind{}, Interfaces: map[string]*Interface{}, Extensions: map[string]*Extension{},
			Addons: map[string]*Addon{}, Calls: map[string]*Schema{}},
	}
	if l.kinds(); len(l.problems) == 0 {
		l.interfaces()
		l.extensions()
		l.verify()
		l.addons(own)
	}
	return l.set, l.problems.Err()
}

type loader struct {
	compiler
	build fs.FS
	set   *Set
}

// document is a file with one definition.
type document struct {
	at   place
	root *yamltext.Node
	spec map[string]any // with the defaults of its kind filled in
	from *yamltext.Node // the node of `spec`
}

func (l *loader) file(files fs.FS, name string) *yamltext.Node {
	data, err := fs.ReadFile(files, name)
	if err == nil {
		var docs []*yamltext.Document
		if docs, err = yamltext.Parse(name, data); err == nil {
			if len(docs) == 1 && docs[0].Root.Kind == yamltext.Map {
				return docs[0].Root
			}
			err = place{file: name}.wrong("the file must hold one document")
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = place{file: name}.wrong("the file is missing")
	}
	l.problems = append(l.problems, fail.All(err)...)
	return nil
}

// list gives the entries of a folder that match pattern.
func (l *loader) list(pattern string) []string {
	files, err := fs.Glob(l.build, pattern)
	if err != nil {
		panic(err)
	}
	return files
}

// definition reads a file and checks it against its own kind. want is the only name that it can have.
func (l *loader) definition(files fs.FS, file, kind, want string) *document {
	root := l.file(files, file)
	if root == nil {
		return nil
	}
	d := &document{at: place{file: file, line: 1}, root: root, from: root.Field("spec")}
	before := len(l.problems)
	envelope := &Schema{Type: "object", Required: []string{"apiVersion", "kind", "metadata", "spec"},
		Names:      []string{"apiVersion", "kind", "metadata", "spec"},
		Additional: &Schema{Never: true},
		Properties: map[string]*Schema{
			"apiVersion": {Enum: []any{APIVersion}},
			"kind":       {Enum: []any{kind}},
			"metadata": {Type: "object", Required: []string{"name"}, Names: []string{"name"}, Additional: &Schema{Never: true},
				Properties: map[string]*Schema{"name": {Enum: []any{want}}}},
			"spec": {Type: "object"},
		}}
	l.misfits(d, envelope.Check("", root.Value()))
	if len(l.problems) > before {
		return nil
	}
	d.spec, _ = d.from.Value().(map[string]any)
	if meta := l.set.Kinds[kind]; meta != nil {
		d.spec, _ = meta.Schema.Fill("spec", d.spec, nil)
		l.misfits(d, meta.Schema.Check("spec", d.spec))
	}
	if len(l.problems) > before {
		return nil
	}
	return d
}

func (l *loader) misfits(d *document, problems []Problem) {
	for _, p := range problems {
		l.wrong(d.place(p.Path), "%s", p.Message)
	}
}

func (d *document) place(at string) place {
	line, _ := d.root.Place(at)
	return place{d.at.file, at, line}
}

// decode puts the checked values of a definition into its Go form.
func (d *document) decode(into any) {
	data, err := json.Marshal(d.spec)
	if err == nil {
		err = json.Unmarshal(data, into)
	}
	if err != nil {
		panic(d.at.file + ": the kind allows what its Go type cannot hold: " + err.Error())
	}
}

// APIVersion is the only `apiVersion`.
const APIVersion = "bootwright.io/v1alpha1"

func (l *loader) kinds() {
	if common := l.file(l.build, "apis/core/common.yaml"); common != nil {
		l.share("apis/core/common.yaml", "common.yaml", common.Field("$defs"))
	}
	// The format of a kind is itself a kind, so that one comes first.
	files := l.list("apis/core/*.yaml")
	slices.SortStableFunc(files, func(a, b string) int {
		if a == b || a != "apis/core/KindDefinition.yaml" && b != "apis/core/KindDefinition.yaml" {
			return 0
		}
		if a == "apis/core/KindDefinition.yaml" {
			return -1
		}
		return 1
	})
	for _, file := range files {
		name := strings.TrimSuffix(path.Base(file), ".yaml")
		if name == "common" {
			continue
		}
		if d := l.definition(l.build, file, "KindDefinition", name); d != nil {
			k := &Kind{Name: name}
			d.decode(k)
			if schema := d.from.Field("schema"); schema != nil {
				k.Schema = l.compile(file, "spec.schema", schema)
			}
			if k.Schema == nil {
				l.wrong(d.place("spec.schema"), "a kind needs a schema")
				continue
			}
			l.set.Kinds[name] = k
		}
	}
}

func (l *loader) interfaces() {
	for _, file := range l.list("apis/core/interfaces/*.yaml") {
		name := strings.TrimSuffix(path.Base(file), ".yaml")
		if name == "call" {
			if root := l.file(l.build, file); root != nil {
				l.share(file, "call.yaml", root.Field("$defs"))
				for _, f := range root.Field("$defs").Fields {
					l.set.Calls[f.Name] = l.compile(file, "$defs."+f.Name, f.Value)
				}
			}
			continue
		}
		d := l.definition(l.build, file, "InterfaceDefinition", name)
		if d == nil {
			continue
		}
		i := &Interface{Name: name}
		d.decode(i)
		for n, o := range i.Operations {
			at := yamltext.Item("operations", n)
			o.Inputs = l.schemas(d, yamltext.Key(at, "inputs"))
			o.Outputs = l.schemas(d, yamltext.Key(at, "outputs"))
		}
		l.set.Interfaces[name] = i
	}
}

// schemas compiles a map of schemas at a path below `spec`.
func (l *loader) schemas(d *document, at string) map[string]*Schema {
	node := d.from.Find(at)
	if node == nil {
		return nil
	}
	all := map[string]*Schema{}
	for _, f := range node.Fields {
		all[f.Name] = l.compile(d.at.file, yamltext.Key("spec."+at, f.Name), f.Value)
	}
	return all
}

func (l *loader) extensions() {
	for _, folder := range l.list("extensions/*") {
		name := path.Base(folder)
		d := l.definition(l.build, folder+"/extension.yaml", "Extension", name)
		if d == nil {
			continue
		}
		e := &Extension{Name: name, Implementations: map[string]*Implementation{}}
		d.decode(e)
		if _, err := fs.Stat(l.build, folder+"/README.md"); err != nil {
			l.wrong(place{file: folder}, "the extension has no `README.md`")
		}
		l.set.Extensions[name] = e
		for _, file := range l.list(folder + "/*/implementation.yaml") {
			at := path.Dir(file)
			d := l.definition(l.build, file, "Implementation", path.Base(at))
			if d == nil {
				continue
			}
			i := &Implementation{Extension: name, Interface: path.Base(at), Folders: []string{at}, at: d.at}
			d.decode(i)
			i.Config = l.schemas(d, "config")
			if l.set.Interfaces[i.Interface] == nil {
				l.wrong(d.place("metadata.name"), "there is no such interface")
				continue
			}
			e.Implementations[i.Interface] = i
		}
	}
	for _, name := range slices.Sorted(maps.Keys(l.set.Extensions)) {
		for _, i := range l.set.Extensions[name].Implementations {
			l.inherit(i, nil)
		}
	}
}

// inherit adds what an implementation lacks from the one that it extends (EXTENSIONS-28).
func (l *loader) inherit(i *Implementation, chain []*Implementation) {
	if i.Extends == "" || len(i.Folders) > 1 {
		return
	}
	at := place{i.at.file, "spec.extends", i.at.line}
	if chain = append(chain, i); slices.ContainsFunc(chain, func(c *Implementation) bool { return c.Extension == i.Extends }) {
		l.wrong(at, "`extends` leads back to the extension itself")
		return
	}
	var base *Implementation
	if e := l.set.Extensions[i.Extends]; e != nil {
		base = e.Implementations[i.Interface]
	}
	if base == nil {
		l.wrong(at, "the extension `%s` has no implementation of `%s`", i.Extends, i.Interface)
		return
	}
	l.inherit(base, chain)
	i.Folders = append(i.Folders, base.Folders...)
	l.inheritConfig(i, base)
	limits := map[string]string{}
	maps.Copy(limits, base.Limits)
	maps.Copy(limits, i.Limits)
	i.Limits = limits
	inheritList(&i.Kinds, base.Kinds)
	inheritList(&i.Facts, base.Facts)
	inheritList(&i.Tools, base.Tools)
	inheritList(&i.Produces, base.Produces)
	inheritList(&i.Keeps, base.Keeps)
	inheritList(&i.Reads, base.Reads)
	i.Physical = i.Physical || base.Physical
	i.Repeatable = i.Repeatable || base.Repeatable
	if i.MediaBy == "" {
		i.MediaBy = base.MediaBy
	}
	if i.FieldManager == "" {
		i.FieldManager = base.FieldManager
	}
}

// inheritConfig joins the schemas of each `config` place.
func (l *loader) inheritConfig(i, base *Implementation) {
	all := map[string]*Schema{}
	maps.Copy(all, base.Config)
	for _, where := range slices.Sorted(maps.Keys(i.Config)) {
		own, other := i.Config[where], all[where]
		if own == nil || other == nil || own.Type != "object" || other.Type != "object" {
			all[where] = own // there is nothing to join, or verify reports it
			continue
		}
		clash := !own.isClosed() || !other.isClosed()
		if clash {
			l.wrong(own.at, "this adds to the settings of the extension `%s`: both need `additionalProperties: false`", i.Extends)
		}
		for _, name := range own.Names {
			if _, ok := other.Properties[name]; ok {
				l.wrong(own.at, "the extension `%s` already has the field `%s` here", i.Extends, name)
				clash = true
			}
		}
		if !clash {
			all[where] = other.join(own)
		}
	}
	i.Config = all
}

func inheritList[V any](own *[]V, base []V) {
	if *own == nil {
		*own = base
	}
}
