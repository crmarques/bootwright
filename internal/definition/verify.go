package definition

import (
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
)

// verify checks what one file cannot show: that every name leads somewhere (DEFINITIONS-29).
func (l *loader) verify() {
	for _, name := range slices.Sorted(maps.Keys(l.set.Kinds)) {
		k := l.set.Kinds[name]
		at := place{k.Schema.at.file, "spec", 1}
		l.schema(k.Schema, nil, scope{kind: k, root: k.Schema, fixed: k.Location != "input"})
		for _, s := range k.ServedBy {
			if l.set.Interfaces[s.Interface] == nil {
				l.wrong(at, "`servedBy` names the interface `%s`, which does not exist", s.Interface)
			}
			target := k.Schema
			if s.From != "" {
				target = l.follow(k.Schema, s.From, true)
			}
			if target.find("extension") == nil {
				l.wrong(at, "`servedBy` finds no field `extension` through `%s`", s.From)
			}
		}
		if holder := l.value(k.Schema, k.MemberOf); k.MemberOf != "" && (holder == nil || holder.Ref == "") {
			l.wrong(at, "`memberOf: %s` is no reference of this kind", k.MemberOf)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(l.set.Interfaces)) {
		for _, o := range l.set.Interfaces[name].Operations {
			for _, schemas := range []map[string]*Schema{o.Inputs, o.Outputs} {
				for _, field := range slices.Sorted(maps.Keys(schemas)) {
					l.schema(schemas[field], nil, scope{fixed: true})
				}
			}
		}
	}
	words := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(l.set.Extensions)) {
		e := l.set.Extensions[name]
		for _, word := range e.Words {
			if other := words[word]; other != "" {
				l.wrong(place{file: "extensions/" + name + "/extension.yaml", line: 1}, "`words` has `%s`, which is a word of `%s`", word, other)
			}
			words[word] = name
		}
		for _, i := range slices.Sorted(maps.Keys(e.Implementations)) {
			l.implementation(e.Implementations[i])
		}
	}
	l.problems = once(l.problems)
}

// once drops repeated findings: a shared shape is checked at each of its uses.
func once(all fail.List) fail.List {
	seen := map[string]bool{}
	return slices.DeleteFunc(all, func(e *fail.Error) bool {
		text := e.Error()
		defer func() { seen[text] = true }()
		return seen[text]
	})
}

func (l *loader) implementation(i *Implementation) {
	service := l.set.Interfaces[i.Interface]
	serves := func(name string) *Kind {
		k := l.set.Kinds[name]
		if k == nil || !slices.ContainsFunc(k.ServedBy, func(s Service) bool { return s.Interface == i.Interface }) {
			return nil
		}
		return k
	}
	// field finds the schema of a place such as `Machine.spec.hardware.nics[].macAddress`.
	field := func(at string) *Schema {
		name, path, _ := strings.Cut(at, ".spec.")
		if k := serves(name); k != nil {
			return l.follow(k.SchemaFor(i), path, false)
		}
		return nil
	}
	at := func(path string) place { return place{i.at.file, "spec." + path, i.at.line} }
	for _, name := range i.Kinds {
		if serves(name) == nil {
			l.wrong(at("kinds"), "`%s` is no kind that this interface serves", name)
		}
	}
	for _, where := range slices.Sorted(maps.Keys(i.Config)) {
		config := i.Config[where]
		name, _, _ := strings.Cut(where, ".")
		k, places := serves(name), map[string]bool{}
		if k != nil {
			k.Schema.bind(name+".spec", func(at string) *Schema { places[at] = true; return nil })
		}
		if !places[where] {
			l.wrong(at("config"), "`%s` is no place for settings that this interface serves", where)
			continue
		}
		if config == nil || config.Type != "object" {
			l.wrong(at("config"), "the settings of `%s` must be of the type `object`", where)
			continue
		}
		l.schema(config, nil, scope{kind: k, root: k.SchemaFor(i), fixed: true})
	}
	for _, f := range i.Facts {
		if serves(f.Kind) == nil {
			l.wrong(at("facts"), "`%s` is no kind that this interface serves", f.Kind)
		}
	}
	for _, where := range i.Reads {
		if field(where) == nil {
			l.wrong(at("reads"), "`%s` is no field that this implementation serves", where)
		}
	}
	if read := service.Operation("read"); len(i.Reads) > 0 && (read == nil || read.Outputs["declared"] == nil) {
		l.wrong(at("reads"), "`read` of this interface has no output `declared` for the values of these fields")
	}
	outputs := map[string]bool{}
	for _, o := range service.Operations {
		for name := range o.Outputs {
			outputs[name] = true
		}
	}
	for _, p := range i.Produces {
		outputs[p.Name] = true
		found := p.Into == ""
		for _, k := range l.set.Kinds {
			if into := l.value(k.SchemaFor(i), p.Into); serves(k.Name) != nil && into != nil && into.Ref == "Secret" {
				found = true
			}
		}
		if !found {
			l.wrong(at("produces"), "`into: %s` is no reference to a Secret", p.Into)
		}
	}
	for _, name := range i.Keeps {
		if !outputs[name] {
			l.wrong(at("keeps"), "`%s` is no output of this interface", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(i.Limits)) {
		if service.Operation(name) == nil {
			l.wrong(at("limits"), "`%s` is no operation of this interface", name)
		}
	}
}

// scope is where a schema stands.
type scope struct {
	kind   *Kind   // whose object holds it, or nil
	root   *Schema // the schema of `spec` of this kind
	beside *Schema // the schema of the object around it
	fixed  bool    // `spec.defaults` of the Environment cannot reach it
	input  bool    // it is of a value input of an add-on
}

// schema checks one schema and those inside it. base is set for a schema that only adds conditions to another one:
// it can name the fields of that one alone.
func (l *loader) schema(s, base *Schema, in scope) {
	if s == nil || s.Never {
		return
	}
	in.fixed = in.fixed || s.Explicit
	l.keywords(s, in)
	object := s
	if base != nil {
		object = base
	}
	if s.Type == "object" && base == nil && !s.says && !s.Config {
		l.wrong(s.at, "an object must say `additionalProperties` (DEFINITIONS-2)")
	}
	if base != nil && len(base.Properties) > 0 {
		for _, name := range slices.Concat(s.Required, s.Names, slices.Sorted(maps.Keys(s.DependentRequired))) {
			if _, ok := s.Properties[name]; base.find(name) == nil && !(ok && s.Type != "") {
				l.wrong(s.at, "the condition names `%s`, which is no field here", name)
			}
		}
	}
	if s.If != nil && !in.fixed && (excludes(s.Then) || excludes(s.Else)) {
		l.decidable(s.If, object, s.at)
	}
	around := in
	around.beside = object
	for _, name := range s.Names {
		field := s.Properties[name]
		if base != nil && base.Properties[name] != nil {
			l.schema(field, base.Properties[name], around)
			continue
		}
		if field == nil || !field.Never && field.Description == "" {
			l.wrong(s.at, "the field `%s` has no `description` (DEFINITIONS-4)", name)
		}
		l.schema(field, nil, around)
	}
	inside := func(own *Schema, of func(*Schema) *Schema) {
		if base != nil && of(base) != nil {
			l.schema(own, of(base), around)
		} else {
			l.schema(own, nil, around)
		}
	}
	inside(s.Additional, func(s *Schema) *Schema { return s.Additional })
	around.beside, around.fixed = in.beside, true // the texts of a plain list are beside what is around the list
	inside(s.Items, func(s *Schema) *Schema { return s.Items })
	for _, part := range slices.Concat(s.AllOf, s.AnyOf, s.OneOf, []*Schema{s.If, s.Then, s.Else}) {
		if part != nil && part.Type == "object" && len(object.Properties) == 0 {
			l.schema(part, nil, in) // a form of its own, not a condition
		} else {
			l.schema(part, object, in)
		}
	}
}

// keywords checks those keywords of one schema that name something.
func (l *loader) keywords(s *Schema, in scope) {
	if s.Default != nil {
		if problems := s.Check("", s.Default); len(problems) > 0 {
			l.wrong(s.at, "the `default` does not fit: %s", problems[0].Message)
		}
	}
	for _, value := range s.Enum {
		if s.Type != "" && !isType(s.Type, value) {
			l.wrong(s.at, "`%v` in `enum` is not of the type `%s`", value, s.Type)
		}
	}
	if beside, ok := strings.CutPrefix(s.Ref, "."); ok {
		if in.beside.find(beside) == nil {
			l.wrong(s.at, "`x-ref: %s` names no field beside it", s.Ref)
		}
	} else if k := l.set.Kinds[s.Ref]; s.Ref != "" && (k == nil || k.Location != "input") {
		l.wrong(s.at, "`x-ref: %s` is no kind of the input files", s.Ref)
	}
	if in.kind != nil && (s.Ref == "Secret") != (s.SecretTypes != nil) {
		l.wrong(s.at, "`x-ref: Secret` and `x-secret` belong together (DEFINITIONS-4)")
	}
	if (s.Exclusive || s.NoOrder) && s.Ref == "" {
		l.wrong(s.at, "`x-exclusive` and `x-order` need an `x-ref` beside them")
	}
	for _, path := range s.RefEntry {
		if list := l.entries(path, in); list == nil || list.Key == nil {
			l.wrong(s.at, "`x-ref-entry: %s` leads to no list with `x-key`", path)
		}
	}
	for _, name := range s.Key {
		if s.Items.find(name) == nil {
			l.wrong(s.at, "`x-key` names `%s`, which is no field of an entry", name)
		}
	}
	if on := in.beside.find(s.CapabilityOn); s.CapabilityOn != "" && (on == nil || on.Ref == "") {
		l.wrong(s.at, "`x-capability-on: %s` names no reference beside it", s.CapabilityOn)
	}
	if in.input {
		l.inputKeywords(s, in)
	} else if s.AddressRange != nil {
		l.wrong(s.at, "`x-address-range` only counts in an input of an add-on")
	}
}

// inputKeywords checks what only holds in a value input of an add-on (DEFINITIONS-39).
func (l *loader) inputKeywords(s *Schema, in scope) {
	if s.RefEntry != nil || s.SecretTypes != nil || s.CapabilityOn != "" || s.Config || s.Explicit || s.Exclusive || s.NoOrder || s.Optional {
		l.wrong(s.at, "only `x-ref`, `x-key`, `x-message` and `x-address-range` count here (DEFINITIONS-39)")
	}
	if s.Ref == "Secret" {
		l.wrong(s.at, "a Secret is an input of `inputs.secrets` (DEFINITIONS-39)")
	}
	if s.AddressRange == nil {
		return
	}
	if len(s.AddressRange) == 2 {
		network, shared := in.beside.find(s.AddressRange[0]), in.beside.find(s.AddressRange[1])
		if network != nil && network.Ref == "Network" && shared != nil && shared.Type == "boolean" {
			return
		}
	}
	l.wrong(s.at, "`x-address-range` needs the names of two fields beside it: an `x-ref: Network`, and a boolean")
}

// entries finds the list that a path of `x-ref-entry` leads to (DEFINITIONS-31).
func (l *loader) entries(path string, in scope) *Schema {
	object, list, ok := strings.Cut(path, ":")
	if !ok {
		return nil
	}
	var kind string
	switch beside, isBeside := strings.CutPrefix(object, "."); {
	case object == "self":
		return l.follow(in.root, list, false)
	case object == "Environment":
		kind = object
	case isBeside:
		if field := in.beside.find(beside); field != nil {
			kind = field.Ref
		}
	default:
		if field := l.follow(in.root, object, false); field != nil {
			kind = field.Ref
		}
	}
	return l.in(kind, func(s *Schema) *Schema { return l.follow(s, list, false) })
}

// in looks for something in the schema of a kind, with the settings of each extension in turn.
func (l *loader) in(kind string, look func(*Schema) *Schema) *Schema {
	k := l.set.Kinds[kind]
	if k == nil {
		return nil
	}
	if found := look(k.Schema); found != nil {
		return found
	}
	for _, e := range l.set.Extensions {
		for _, i := range e.Implementations {
			if found := look(k.SchemaFor(i)); found != nil {
				return found
			}
		}
	}
	return nil
}

// value finds the schema of a value by its path in the object, such as `spec.clusterRef`.
func (l *loader) value(s *Schema, path string) *Schema {
	if path, ok := strings.CutPrefix(path, "spec."); ok {
		return l.follow(s, path, false)
	}
	return nil
}

// follow gives the schema of the field at a path such as `hardware.nics[].name`. A reference on the way leads into
// the object that it names, and with into also the last one does.
func (l *loader) follow(s *Schema, path string, into bool) *Schema {
	name, rest, more := strings.Cut(path, ".")
	name, isList := strings.CutSuffix(name, "[]")
	field := s.find(name)
	if field != nil && isList {
		field = field.Items
	}
	if field == nil || !more && !into {
		return field
	}
	if field.Ref != "" {
		return l.in(field.Ref, func(s *Schema) *Schema {
			if !more {
				return s
			}
			return l.follow(s, rest, into)
		})
	}
	if !more {
		return nil
	}
	return l.follow(field, rest, into)
}

// find gives the schema of a field, also of one that only a branch declares.
func (s *Schema) find(name string) *Schema {
	if s == nil {
		return nil
	}
	if field := s.Properties[name]; field != nil && !field.Never {
		return field
	}
	for _, part := range slices.Concat(s.AllOf, s.AnyOf, s.OneOf, []*Schema{s.Then, s.Else}) {
		if field := part.find(name); field != nil {
			return field
		}
	}
	return nil
}

// excludes says whether a schema takes a field away.
func excludes(s *Schema) bool {
	if s == nil {
		return false
	}
	if s.Additional != nil && s.Additional.Never {
		return true
	}
	for _, field := range s.Properties {
		if field != nil && field.Never || excludes(field) {
			return true
		}
	}
	return false
}

// decidable checks that no default of the Environment can turn a condition that excludes fields (DEFINITIONS-33).
func (l *loader) decidable(condition, object *Schema, at place) {
	for _, name := range slices.Concat(condition.Required, condition.Names) {
		field := object.find(name)
		if field == nil || field.Explicit || field.Config {
			continue
		}
		if inner := condition.Properties[name]; inner != nil && len(inner.Required)+len(inner.Names) > 0 {
			l.decidable(inner, field, at)
		} else {
			l.wrong(at, "a condition that excludes fields depends on `%s`, which is not marked `x-explicit` (DEFINITIONS-33)", name)
		}
	}
}
