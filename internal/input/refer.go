package input

import (
	"fmt"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// refer is stage 4: every name leads to something that is declared.
func (l *loader) refer() {
	objects := l.Objects()
	bad := map[*Object]bool{}
	for _, o := range objects {
		if o.schema == nil {
			continue
		}
		r := referrer{loader: l, object: o}
		o.schema.Walk("spec", o.Spec, r.visit)
		bad[o] = r.bad
	}
	for _, o := range objects {
		if bad[o] {
			l.drop(o)
		}
	}
}

type referrer struct {
	*loader
	object *Object
	bad    bool
}

func (r *referrer) wrong(at definition.Spot, code, format string, args ...any) {
	r.bad = true
	r.add(r.object.Wrong(at.Path, code, format, args...))
}

func (r *referrer) visit(at definition.Spot) {
	s := at.Schema
	if text, ok := at.Value.(string); ok {
		switch {
		case s.Ref != "":
			r.named(at, text)
		case s.RefEntry != nil:
			r.entry(at, text)
		}
	}
	if s.CapabilityOn != "" {
		if on, _ := r.beside(at, s.CapabilityOn); on != nil {
			for i, name := range texts(at.Value) {
				r.object.Needs = append(r.object.Needs, Need{yamltext.Item(at.Path, i), name, on})
			}
		}
	}
}

func (r *referrer) named(at definition.Spot, name string) {
	kind := at.Schema.Ref
	if field, ok := strings.CutPrefix(kind, "."); ok {
		kind, _ = at.Beside[field].(string)
	}
	to := r.Object(kind, name)
	if to == nil {
		if r.dropped(kind, name) {
			return
		}
		var known []string
		for _, o := range r.Objects(kind) {
			known = append(known, o.Name)
		}
		if kind == "Secret" { // somebody may have put the value there
			r.wrong(at, unknownReference, "no declared `Secret` has the name that stands here%s", meant(name, known))
		} else {
			r.wrong(at, unknownReference, "there is no `%s` with the name `%s`%s", kind, name, meant(name, known))
		}
		return
	}
	if kind == "Secret" && !slices.Contains(at.Schema.SecretTypes, to.Text("spec.type")) {
		r.wrong(at, invalid, "`%s` has the type `%s`. This field takes `%s`", to.ID(), to.Text("spec.type"), strings.Join(at.Schema.SecretTypes, "`, `"))
		return
	}
	r.object.References = append(r.object.References, Reference{Path: at.Path, Object: to, Order: !at.Schema.NoOrder, Exclusive: at.Schema.Exclusive})
}

// beside gives the object that a reference beside a value names. It also says whether the reference has a value.
func (r *referrer) beside(at definition.Spot, field string) (*Object, bool) {
	name, _ := at.Beside[field].(string)
	if name == "" {
		return nil, false
	}
	var to *Object
	r.object.schema.Walk("spec", r.object.Spec, func(other definition.Spot) {
		if other.Path == yamltext.Key(at.Above, field) && other.Schema.Ref != "" {
			to = r.Object(other.Schema.Ref, name)
		}
	})
	return to, true
}

func (r *referrer) entry(at definition.Spot, key string) {
	var places []string
	var known []string
	for _, way := range at.Schema.RefEntry {
		object, list, _ := strings.Cut(way, ":")
		var to *Object
		given := true
		switch field, isBeside := strings.CutPrefix(object, "."); {
		case object == "self":
			to = r.object
		case object == "Environment":
			to = r.Environment
		case isBeside:
			to, given = r.beside(at, field)
		default:
			var broken bool
			if to, broken = r.lead(r.object, object); to == nil && !broken {
				given = r.object.Get("spec."+object) != nil
			}
		}
		if !given {
			continue
		}
		if to == nil {
			return // DEFINITIONS-35: the reference itself is reported
		}
		found := to.keys("spec." + list)
		if slices.Contains(found, key) {
			r.object.References = append(r.object.References, Reference{Path: at.Path, Object: to, Entry: key})
			return
		}
		known = append(known, found...)
		places = append(places, "`spec."+list+"` of `"+to.ID()+"`")
	}
	if places == nil {
		r.wrong(at, unknownReference, "this names an entry of a list, but the object with the list is not declared here")
		return
	}
	r.wrong(at, unknownReference, "there is no entry `%s` in %s%s", key, strings.Join(places, " or "), meant(key, known))
}

// keys gives the keys of a list with `x-key` (DEFINITIONS-34).
func (o *Object) keys(path string) []string {
	var found []string
	o.schema.Walk("spec", o.Spec, func(at definition.Spot) {
		if at.Path == path && at.Schema.Key != nil && found == nil {
			items, _ := at.Value.([]any)
			for _, item := range items {
				found = append(found, definition.EntryKey(at.Schema.Key, item))
			}
		}
	})
	return found
}

// Known takes the entries out of a real value that name an object that is not declared, and gives these names. When it
// is no list of members that can go one by one, nothing of the value stays.
func (m *Model) Known(schema *definition.Schema, real any) (kept any, unknown []string) {
	keyed := false
	out := map[int]bool{} // the entries that go
	schema.Walk("", real, func(at definition.Spot) {
		keyed = keyed || at.Path == "" && at.Schema.Key != nil
		kind, name := at.Schema.Ref, fmt.Sprint(at.Value)
		if kind == ".kind" {
			kind, _ = at.Beside["kind"].(string)
		}
		if kind == "" || at.Value == nil || m.Object(kind, name) != nil {
			return
		}
		if inside, _ := yamltext.Split(at.Path); len(inside) > 0 && inside[0].List {
			out[inside[0].Index] = true
		}
		if id := kind + "/" + name; !slices.Contains(unknown, id) {
			unknown = append(unknown, id)
		}
	})
	if len(unknown) == 0 {
		return real, nil
	}
	if !keyed {
		return nil, unknown
	}
	items, _ := real.([]any)
	left := []any{}
	for i, item := range items {
		if !out[i] {
			left = append(left, item)
		}
	}
	return left, unknown
}
