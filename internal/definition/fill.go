package definition

import (
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/yamltext"
)

// Source says where a value comes from that Fill added.
type Source int

const (
	Declared       Source = iota
	FromDefaults          // the values that the caller gave beside the object
	FromDefinition        // `default` of the schema
)

// Fill gives a copy of value with every absent field that has a value elsewhere, and where each added one comes
// from, by its path. A field without a value (`null` or an empty text) becomes an absent one. The steps are those of
// specs/api/environment.md, which also says why a field that a condition excludes is never filled.
func (s *Schema) Fill(path string, value, defaults map[string]any) (map[string]any, map[string]Source) {
	f := filler{from: map[string]Source{}}
	filled, _ := clone(value).(map[string]any)
	f.object([]*Schema{s}, filled, defaults, path)
	return filled, f.from
}

type filler struct{ from map[string]Source }

func (f *filler) value(schemas []*Schema, value any, defaults map[string]any, path string) {
	switch v := value.(type) {
	case map[string]any:
		f.object(schemas, v, defaults, path)
	case []any:
		var items []*Schema
		for _, s := range schemas {
			if s != nil && s.Items != nil {
				items = append(items, s.Items)
			}
		}
		for i, item := range v {
			f.value(items, item, nil, yamltext.Item(path, i))
		}
	}
}

func (f *filler) object(schemas []*Schema, value, defaults map[string]any, path string) {
	empty := map[string]bool{}
	for name, v := range value {
		if (v == nil || v == "") && len(declaredFields(schemas, name)) > 0 {
			delete(value, name)
			empty[name] = true
		}
	}
	own := schemas
	schemas = applying(schemas, value, false, func(condition *Schema) { f.decide(condition, own, value, path) })
	for _, name := range fieldNames(schemas) {
		if _, ok := value[name]; ok || closed(schemas, name) {
			continue
		}
		if v := defaults[name]; v != nil && v != "" && !empty[name] {
			value[name] = clone(v)
			f.from[yamltext.Key(path, name)] = FromDefaults
		} else {
			f.fixed(schemas, value, name, path)
		}
	}
	for name, v := range value {
		at := yamltext.Key(path, name)
		var inner map[string]any
		// A map with free keys counts as one value, and one that came from the defaults is complete.
		if fields := declaredFields(schemas, name); f.from[at] == Declared && len(fieldNames(fields)) > 0 {
			inner, _ = defaults[name].(map[string]any)
		}
		f.value(fields(schemas, name), v, inner, at)
	}
}

// fixed sets an absent field to the `default` of its definition.
func (f *filler) fixed(schemas []*Schema, value map[string]any, name, path string) {
	for _, field := range declaredFields(schemas, name) {
		if field.Default != nil {
			value[name] = clone(field.Default)
			f.from[yamltext.Key(path, name)] = FromDefinition
			return
		}
	}
}

// decide fills the fields that a condition asks for, so that it is decided on what will stand there.
func (f *filler) decide(condition *Schema, schemas []*Schema, value map[string]any, path string) {
	if condition == nil {
		return
	}
	for _, name := range slices.Concat(condition.Required, condition.Names) {
		if v, ok := value[name]; !ok || v == nil {
			f.fixed(schemas, value, name, path)
		} else if inner, ok := v.(map[string]any); ok {
			f.decide(condition.Properties[name], fields(schemas, name), inner, yamltext.Key(path, name))
		}
	}
	for _, part := range slices.Concat(condition.AllOf, condition.AnyOf, condition.OneOf) {
		f.decide(part, schemas, value, path)
	}
}

// applying gives the schemas that count for a value: those given, and what their `allOf` and conditions add. With
// choices also the branches of `anyOf` and `oneOf` that fit. before is called with each condition before it is
// decided.
func applying(schemas []*Schema, value any, choices bool, before func(condition *Schema)) []*Schema {
	var all []*Schema
	for queue := slices.Clone(schemas); len(queue) > 0; queue = queue[1:] {
		s := queue[0]
		if s == nil || s.Never {
			continue
		}
		all = append(all, s)
		queue = append(queue, s.AllOf...)
		if s.If != nil {
			if before != nil {
				before(s.If)
			}
			if s.If.fits(value) {
				queue = append(queue, s.Then)
			} else {
				queue = append(queue, s.Else)
			}
		}
		if choices {
			for _, branch := range slices.Concat(s.AnyOf, s.OneOf) {
				if branch.fits(value) {
					queue = append(queue, branch)
				}
			}
		}
	}
	return all
}

// closed says whether one of the schemas that count for an object excludes a field.
func closed(schemas []*Schema, name string) bool {
	return slices.ContainsFunc(schemas, func(s *Schema) bool {
		field := s.field(name)
		return field != nil && field.Never
	})
}

func fieldNames(schemas []*Schema) []string {
	all := map[string]bool{}
	for _, s := range schemas {
		if s != nil {
			for _, name := range s.Names {
				all[name] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(all))
}

// declaredFields gives what the schemas say about a field that they declare by its name.
func declaredFields(schemas []*Schema, name string) []*Schema {
	var found []*Schema
	for _, s := range schemas {
		if s != nil && s.Properties[name] != nil && !s.Properties[name].Never {
			found = append(found, s.Properties[name])
		}
	}
	return found
}

// fields gives what the schemas say about a field, also about one of a map with free keys.
func fields(schemas []*Schema, name string) []*Schema {
	var found []*Schema
	for _, s := range schemas {
		if field := s.field(name); field != nil && !field.Never {
			found = append(found, field)
		}
	}
	return found
}

func clone(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for name, inner := range v {
			out[name] = clone(inner)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, inner := range v {
			out[i] = clone(inner)
		}
		return out
	}
	return value
}

// CheckDefaults checks values that Fill takes as defaults: a part of an object. What depends on the whole object,
// such as a required field, shows only at the objects.
func (s *Schema) CheckDefaults(path string, value any) []Problem {
	c := checker{seen: map[Problem]bool{}}
	c.part(s, path, value)
	return c.problems
}

func (c *checker) part(s *Schema, path string, value any) {
	if s != nil && (s.Explicit || s.Config) {
		c.say("", path, "this field has no default here: each object declares it itself")
		return
	}
	object, ok := value.(map[string]any)
	if !ok || s == nil || len(s.Properties) == 0 {
		(&filler{from: map[string]Source{}}).value([]*Schema{s}, value, nil, path)
		c.check(s, path, value, "")
		return
	}
	for _, name := range slices.Sorted(maps.Keys(object)) {
		at := yamltext.Key(path, name)
		if field, ok := s.Properties[name]; !ok {
			c.say("", at, "%s", unknown(name, s.Names))
		} else if v := object[name]; v != nil && v != "" {
			c.part(field, at, v)
		}
	}
}

// Complete gives a copy of a value of any type with the defaults of its definition.
func (s *Schema) Complete(value any) any {
	value = clone(value)
	(&filler{from: map[string]Source{}}).value([]*Schema{s}, value, nil, "")
	return value
}
