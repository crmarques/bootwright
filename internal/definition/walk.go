package definition

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/yamltext"
)

// Spot is one value inside an object with one of the schemas that count for it.
type Spot struct {
	Path   string         // `spec.nodes[0].machineRef`
	Place  string         // `spec.nodes[].machineRef`
	Beside map[string]any // the innermost map that holds it, also through a plain list
	Above  string         // the path of that map
	Value  any
	Schema *Schema
}

// Walk calls visit for every value below value that a schema describes, in a fixed order. Conditions and choices are
// decided first, so it only shows schemas that really count.
func (s *Schema) Walk(path string, value any, visit func(Spot)) {
	walk([]*Schema{s}, Spot{Path: path, Place: path, Value: value}, visit)
}

func walk(schemas []*Schema, at Spot, visit func(Spot)) {
	schemas = applying(schemas, at.Value, true, nil)
	for _, s := range schemas {
		at.Schema = s
		visit(at)
	}
	switch v := at.Value.(type) {
	case map[string]any:
		for _, name := range slices.Sorted(maps.Keys(v)) {
			inner := Spot{Path: yamltext.Key(at.Path, name), Place: at.Place + "[]", Beside: v, Above: at.Path, Value: v[name]}
			if len(declaredFields(schemas, name)) > 0 {
				inner.Place = at.Place + "." + name
			}
			walk(fields(schemas, name), inner, visit)
		}
	case []any:
		var items []*Schema
		for _, s := range schemas {
			items = append(items, s.Items)
		}
		for i, item := range v {
			walk(items, Spot{Path: yamltext.Item(at.Path, i), Place: at.Place + "[]", Beside: at.Beside, Above: at.Above, Value: item}, visit)
		}
	}
}

// Canonical gives the form of a value that records keep and compare: a list with `x-key` is a map from the key of
// each entry, such as `[name=store-01]`, to the entry, because its order has no meaning (OBJECTS-31).
func (s *Schema) Canonical(value any) any { return canonical([]*Schema{s}, value) }

func canonical(schemas []*Schema, value any) any {
	schemas = applying(schemas, value, true, nil)
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for name, inner := range v {
			out[name] = canonical(fields(schemas, name), inner)
		}
		return out
	case []any:
		var items []*Schema
		var key []string
		for _, s := range schemas {
			items = append(items, s.Items)
			if s.Key != nil {
				key = s.Key
			}
		}
		list, keyed := make([]any, len(v)), map[string]any{}
		for i, item := range v {
			list[i] = canonical(items, item)
			keyed[entryStep(key, item)] = list[i]
		}
		if key != nil && len(keyed) == len(list) {
			return keyed
		}
		return list
	}
	return value
}

func entryStep(key []string, entry any) string {
	object, _ := entry.(map[string]any)
	var match []yamltext.Match
	for _, name := range key {
		if value, ok := object[name]; ok {
			match = append(match, yamltext.Match{Field: name, Value: yamltext.Text(value)})
		}
	}
	return yamltext.Entry("", match...)
}

// Difference is one field that differs. A nil value means that the field is absent.
type Difference struct {
	Path string `json:"path"`
	Old  any    `json:"old"`
	New  any    `json:"new"`
}

// Differences compares two values in the form of Canonical, for example one out of a record (see Decode).
func Differences(path string, old, new any) []Difference {
	a, isMap := old.(map[string]any)
	b, both := new.(map[string]any)
	if !isMap || !both {
		if reflect.DeepEqual(old, new) {
			return nil
		}
		return []Difference{{path, old, new}}
	}
	all := maps.Clone(a)
	maps.Copy(all, b)
	var found []Difference
	for _, name := range slices.Sorted(maps.Keys(all)) {
		at := path + name
		if !strings.HasPrefix(name, "[") {
			at = yamltext.Key(path, name)
		}
		found = append(found, Differences(at, a[name], b[name])...)
	}
	return found
}

// Digest gives the SHA-256 of a value as JSON with sorted keys.
func Digest(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err) // values of YAML and JSON always have a JSON form
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Decode reads JSON into the plain values that this package works with: a whole number becomes an int64.
func Decode(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return numbers(value), nil
}

func numbers(value any) any {
	switch v := value.(type) {
	case json.Number:
		if whole, err := v.Int64(); err == nil {
			return whole
		}
		point, _ := v.Float64()
		return point
	case map[string]any:
		for name, inner := range v {
			v[name] = numbers(inner)
		}
	case []any:
		for i, inner := range v {
			v[i] = numbers(inner)
		}
	}
	return value
}

// Inside gives the schema of a field or entry of value, with everything that conditions and choices say about it.
func (s *Schema) Inside(value any, step yamltext.Step) *Schema {
	inner := &Schema{}
	for _, part := range applying([]*Schema{s}, value, true, nil) {
		if step.List {
			inner.AllOf = append(inner.AllOf, part.Items)
		} else {
			inner.AllOf = append(inner.AllOf, part.field(step.Key))
		}
	}
	return inner
}
