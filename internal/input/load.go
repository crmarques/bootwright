package input

import (
	"cmp"
	"errors"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/yamltext"
)

const (
	invalid          = "input.invalid"
	unknownReference = "input.unknown-reference"
	unknownExtension = "input.unknown-extension"
)

// Stage is a check that needs a whole model. It runs only when everything before it found nothing.
type Stage func(*Model) fail.List

// Load reads the input of a repository and checks it. The stages are those of INPUT-8: the first six are here, and
// later ones, such as `validate` of the extensions, come from the caller.
func Load(repository fs.FS, definitions *definition.Set, later ...Stage) (*Model, error) {
	l := loader{repository: repository, said: map[string]bool{}, Model: &Model{
		Definitions: definitions, objects: map[string]*Object{}, failed: map[string]bool{}, names: map[string]bool{},
	}}
	docs := l.read()
	if len(l.problems) > 0 {
		return nil, l.problems.Err()
	}
	l.identify(docs)
	l.complete()
	l.refer()
	l.bind()
	l.relate()
	for _, stage := range later {
		if len(l.problems) == 0 {
			l.problems = stage(l.Model)
		}
	}
	if err := l.problems.Err(); err != nil {
		return nil, err
	}
	_ = l.Notes.Err() // puts them in order
	return l.Model, nil
}

type loader struct {
	*Model
	repository fs.FS
	problems   fail.List
	said       map[string]bool // the text of each problem
	folders    []string        // the folders of `gitops-repos/`
}

// add keeps each finding once: several targets of a binding find the same.
func (l *loader) add(problems ...*fail.Error) {
	for _, e := range problems {
		if text := e.Error(); !l.said[text] {
			l.said[text] = true
			l.problems = append(l.problems, e)
		}
	}
}

// drop leaves an object out of the later stages, because it did not pass this one.
func (l *loader) drop(o *Object) {
	l.failed[o.Kind.Name] = true
	delete(l.objects, o.ID())
}

type document struct {
	*yamltext.Document
	index int
	alone bool // no other document stands in the file
}

// read is stage 1.
func (l *loader) read() []document {
	var docs []document
	refuse := func(file, format string, args ...any) {
		e := fail.New(invalid, format, args...)
		e.File = file
		l.add(e)
	}
	walk := func(folder string, use func(file string)) {
		err := fs.WalkDir(l.repository, folder, func(file string, entry fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case entry.IsDir():
				return nil
			case entry.Type()&fs.ModeSymlink != 0:
				refuse(file, "a symbolic link cannot stand here")
			case !entry.Type().IsRegular():
				refuse(file, "this is no regular file")
			default:
				if info, err := entry.Info(); err != nil {
					return err
				} else if info.Size() > yamltext.MaxBytes {
					refuse(file, "the file is larger than 1 MiB")
				} else {
					use(file)
				}
			}
			return nil
		})
		if err != nil && !(folder == "gitops-repos" && errors.Is(err, fs.ErrNotExist)) {
			refuse(folder, "the folder cannot be read: %v", errors.Unwrap(err))
		}
	}
	top, _ := fs.ReadDir(l.repository, ".")
	for _, entry := range top {
		if slices.Contains([]string{"input-files", "gitops-repos", "addons"}, entry.Name()) && !entry.IsDir() {
			refuse(entry.Name(), "this must be a folder")
			return nil
		}
	}
	walk("input-files", func(file string) {
		if ending := path.Ext(file); ending != ".yaml" && ending != ".yml" {
			return
		}
		data, err := fs.ReadFile(l.repository, file)
		if err != nil {
			refuse(file, "the file cannot be read: %v", errors.Unwrap(err))
			return
		}
		all, err := yamltext.Parse(file, data)
		if err != nil {
			l.add(fail.All(err)...)
			return
		}
		full := 0
		for i, d := range all {
			if d.Root.Kind != yamltext.Scalar || d.Root.Scalar != nil {
				docs = append(docs, document{d, i, false})
				full++
			}
		}
		if full == 0 {
			refuse(file, "the file holds no object")
		} else if full == 1 {
			docs[len(docs)-1].alone = true
		}
	})
	walk("gitops-repos", func(file string) { l.add(secretsIn(l.repository, file)...) })
	l.add(FindSecrets(l.repository, "addons")...)
	repositories, _ := fs.ReadDir(l.repository, "gitops-repos")
	for _, entry := range repositories {
		if entry.IsDir() {
			l.folders = append(l.folders, entry.Name())
		}
	}
	return docs
}

var (
	labelValue = regexp.MustCompile(`^([A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?)?$`)
	labelKey   = regexp.MustCompile(`^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$`)
)

// envelope is what every object has around its `spec`.
var envelope = &definition.Schema{
	Type: "object", Required: []string{"metadata"}, Names: []string{"apiVersion", "kind", "metadata", "spec"},
	Additional: &definition.Schema{Never: true},
	Properties: map[string]*definition.Schema{
		"apiVersion": nil,
		"kind":       nil,
		"metadata": {Type: "object", Required: []string{"name"}, Names: []string{"name", "labels"}, Additional: &definition.Schema{Never: true},
			Properties: map[string]*definition.Schema{
				"name": {Type: "string", Pattern: definition.Label,
					Message: "a name has 1 to 63 lower-case letters, digits and `-`, with a letter or digit at both ends"},
				"labels": {Type: "object", Additional: &definition.Schema{Type: "string", Pattern: labelValue,
					Message: "the value of a label is a text of at most 63 letters, digits, `-`, `_` and `.`, with a letter or digit at both ends"}},
			}},
		"spec": nil,
	},
}

// identify is stage 2: it makes the objects and finds the extension of each.
func (l *loader) identify(docs []document) {
	for _, d := range docs {
		if o := l.object(d); o != nil {
			if other := l.objects[o.ID()]; other != nil {
				l.failed[o.Kind.Name] = true
				first := other.Origin("metadata.name")
				l.add(o.Wrong("metadata.name", invalid, "this object is declared twice, first in %s:%d", first.File, first.Line))
				continue
			}
			l.objects[o.ID()], l.names[o.ID()] = o, true
		}
	}
	environments := l.Objects("Environment")
	switch len(environments) {
	case 0:
		if !l.failed["Environment"] {
			e := fail.New(invalid, "the input has no `Environment`: it needs exactly one")
			e.File = "input-files"
			l.add(e)
		}
		l.failed["Environment"] = true
	case 1:
		l.Environment = environments[0]
	default:
		for _, o := range environments[1:] {
			l.add(o.Wrong("metadata.name", invalid, "the input has exactly one `Environment`, and `%s` is there too", environments[0].ID()))
		}
		l.failed["Environment"] = true
	}
	for _, o := range l.Objects() {
		if e := l.Definitions.Extensions[o.Extension]; o.Extension != "" && e == nil {
			known := slices.Sorted(maps.Keys(l.Definitions.Extensions))
			l.add(o.Wrong("spec.extension", unknownExtension, "there is no such extension%s", meant(o.Extension, known)))
			l.drop(o)
		} else if name := o.Text("spec.addon"); o.Kind.Name == "AddonBinding" && name != "" && l.Definitions.Addons[name] == nil {
			known := slices.Sorted(maps.Keys(l.Definitions.Addons))
			l.add(o.Wrong("spec.addon", unknownExtension, "there is no such add-on%s", meant(name, known)))
			l.drop(o)
		}
	}
}

// meant ends a message about a wrong name with the one that a person probably meant, or with a short choice.
func meant(word string, known []string) string {
	if near := definition.Similar(word, known); near != "" {
		return ". Did you mean `" + near + "`?"
	}
	if len(known) == 0 || len(known) > 12 {
		return ""
	}
	return ". Possible are `" + strings.Join(known, "`, `") + "`"
}

// dropped says whether an object is absent only because it, or a file that may be it, already failed.
func (l *loader) dropped(kind, name string) bool {
	return l.Object(kind, name) == nil && (l.names[kind+"/"+name] || l.names[kind+"/"])
}

// object reads the parts around `spec`. It gives nil when the document is none.
func (l *loader) object(d document) *Object {
	id := ""
	refuse := func(at, format string, args ...any) {
		e := fail.New(invalid, format, args...)
		e.File, e.Path, e.Object = d.File, at, id
		e.Line = d.Root.Place(at)
		l.add(e)
	}
	root, isMap := d.Root.Value().(map[string]any)
	version, _ := root["apiVersion"].(string)
	name, _ := root["kind"].(string)
	metadata, _ := root["metadata"].(map[string]any)
	own, _ := metadata["name"].(string)
	if !definition.Label.MatchString(own) {
		own = ""
	}
	kind := l.Definitions.Kinds[name]
	if kind != nil && own != "" {
		id = name + "/" + own
	}
	// failed keeps the later stages from blaming the objects that name this one.
	failed := func(kind string) {
		l.failed[kind], l.names[kind+"/"+own] = true, true
	}
	switch {
	case !isMap:
		refuse("", "the document is no object: it needs `apiVersion`, `kind`, `metadata` and `spec`")
		return nil
	case version != definition.APIVersion:
		refuse("apiVersion", "this must be `%s`", definition.APIVersion)
		failed(name)
		return nil
	case kind == nil:
		var known []string
		for name, k := range l.Definitions.Kinds {
			if k.Location == "input" {
				known = append(known, name)
			}
		}
		refuse("kind", "there is no such kind%s", meant(name, slices.Sorted(slices.Values(known))))
		failed(definition.Similar(name, known))
		return nil
	case kind.Name == "Addon":
		refuse("kind", "an `Addon` does not belong into `input-files/`: it is the file `addons/<name>/addon.yaml`")
		return nil
	case kind.Location != "input":
		refuse("kind", "`%s` is a part of Bootwright, and no kind of the input", name)
		return nil
	}
	before := len(l.problems)
	for _, p := range envelope.Check("", root) {
		refuse(p.Path, "%s", p.Message)
	}
	labels := map[string]string{}
	given, _ := metadata["labels"].(map[string]any)
	for key, value := range given {
		if labels[key], _ = value.(string); !labelKey.MatchString(key) {
			refuse(yamltext.Key("metadata.labels", key), "this is no valid key of a label")
		}
	}
	spec, ok := root["spec"].(map[string]any)
	if !ok && root["spec"] != nil {
		refuse("spec", "this must be a map")
	}
	if name != "Secret" && !d.alone {
		refuse("kind", "a file holds one object. Only `Secret` objects can share a file")
	}
	if len(l.problems) > before {
		failed(name)
		return nil
	}
	if spec == nil {
		spec = map[string]any{}
	}
	o := &Object{Kind: kind, Labels: labels, Spec: spec, Name: own, doc: d.Document, index: d.index, serving: map[string]*definition.Implementation{}}
	o.Extension, _ = spec["extension"].(string)
	return o
}

// complete is stage 3: it fills in the defaults and checks every object with the schema of its kind.
func (l *loader) complete() {
	defaults, refused := map[string]any{}, map[string]bool{}
	if e := l.Environment; e != nil {
		if e.schema = e.Kind.Schema; !l.fill(e, nil) {
			l.Environment = nil
		} else {
			defaults, refused = l.defaults(e)
		}
	}
	// The way to the extension of an object can lead through references that come from a default.
	declared := map[*Object]map[string]any{}
	for _, o := range l.Objects() {
		if o.Kind.Name == "Environment" {
			continue
		}
		declared[o] = o.Spec
		given, _ := defaults[o.Kind.Name].(map[string]any)
		o.Spec, _ = o.Kind.Schema.Fill("spec", o.Spec, given)
	}
	all := l.Objects()
	serving := map[*Object][]*definition.Implementation{}
	for _, o := range all {
		if o.Kind.Name != "Environment" {
			serving[o] = l.serve(o)
		}
	}
	for _, o := range all {
		if o.Kind.Name == "Environment" || l.objects[o.ID()] == nil {
			continue
		}
		if refused[o.Kind.Name] {
			l.drop(o) // its message would only repeat what is wrong in the Environment
			continue
		}
		o.Spec, o.environment = declared[o], l.Environment
		o.schema = o.Kind.SchemaFor(serving[o]...)
		given, _ := defaults[o.Kind.Name].(map[string]any)
		l.fill(o, given)
	}
}

func (l *loader) fill(o *Object, defaults map[string]any) bool {
	o.Spec, o.from = o.schema.Fill("spec", o.Spec, defaults)
	problems := o.schema.Check("spec", o.Spec)
	for _, p := range problems {
		l.add(o.Wrong(p.Path, invalid, "%s", p.Message))
	}
	if len(problems) > 0 {
		l.drop(o)
	}
	return len(problems) == 0
}

// defaults gives `spec.defaults` of the Environment, and the kinds whose entry is wrong.
func (l *loader) defaults(e *Object) (map[string]any, map[string]bool) {
	defaults, _ := e.Spec["defaults"].(map[string]any)
	refused := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(defaults)) {
		at := yamltext.Key("spec.defaults", name)
		k := l.Definitions.Kinds[name]
		if k == nil || k.Location != "input" || name == "Environment" {
			l.add(e.Wrong(at, invalid, "this is no kind that can have defaults"))
			continue
		}
		for _, p := range k.Schema.CheckDefaults(at, defaults[name]) {
			refused[name] = true
			l.add(e.Wrong(p.Path, invalid, "%s", p.Message))
		}
	}
	return defaults, refused
}

// serve finds the implementations of an object (OBJECTS-34, OBJECTS-39).
func (l *loader) serve(o *Object) []*definition.Implementation {
	var all []*definition.Implementation
	for _, s := range o.Kind.ServedBy {
		owner, broken := l.lead(o, s.From)
		if broken { // what hangs on a dropped object cannot be checked either
			l.drop(o)
			return nil
		}
		if owner == nil || owner.Extension == "" { // absent, or reported elsewhere
			continue
		}
		i := l.Definitions.Extensions[owner.Extension].Implementations[s.Interface]
		if i == nil || i.Kinds != nil && !slices.Contains(i.Kinds, o.Kind.Name) {
			var others []string
			for name, e := range l.Definitions.Extensions {
				if i := e.Implementations[s.Interface]; i != nil && (i.Kinds == nil || slices.Contains(i.Kinds, o.Kind.Name)) {
					others = append(others, "`"+name+"`")
				}
			}
			slices.Sort(others)
			at := "spec.extension"
			if s.From != "" {
				at = "spec." + s.From
			}
			l.add(o.Wrong(at, unknownExtension, "the extension `%s` does not serve a `%s`. Possible are: %s", owner.Extension, o.Kind.Name, strings.Join(others, ", ")))
			l.drop(o)
			return nil
		}
		o.serving[s.Interface] = i
		all = append(all, i)
	}
	return all
}

// lead gives the object that the references at a path such as `hardware.hostRef.providerRef` lead to, or nil. It works
// before the references are checked. broken says that a dropped object is on the way.
func (l *loader) lead(o *Object, way string) (to *Object, broken bool) {
	if way == "" {
		return o, false
	}
	var value any = o.Spec
	schema := cmp.Or(o.schema, o.Kind.Schema)
	steps := strings.Split(way, ".")
	for i, step := range steps {
		schema = schema.Inside(value, yamltext.Step{Key: step})
		fields, _ := value.(map[string]any)
		value = fields[step]
		kind := ""
		for _, part := range schema.AllOf {
			if part != nil && part.Ref != "" {
				kind = part.Ref
			}
		}
		if kind == "" {
			continue
		}
		name, _ := value.(string)
		if name == "" {
			return nil, false
		}
		next := l.Object(kind, name)
		if next == nil {
			return nil, l.dropped(kind, name)
		}
		return l.lead(next, strings.Join(steps[i+1:], "."))
	}
	return nil, false
}
