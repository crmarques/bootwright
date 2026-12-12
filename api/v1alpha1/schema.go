package v1alpha1

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
)

type schema = map[string]any

// JSONSchema describes one kind or, for an empty kind, the complete v1alpha1
// document set. It checks structure. Selectors, cross-field constraints and
// external references still require validation.
func JSONSchema(kind Kind) ([]byte, error) {
	kinds := Kinds()
	if kind != "" {
		if kind.Location() == "" {
			return nil, errors.New("unknown kind")
		}
		kinds = []Kind{kind}
	}
	variants := make([]schema, 0, len(kinds))
	for _, k := range kinds {
		env := typeSchema(reflect.TypeFor[Object](), false)
		props := env["properties"].(schema)
		props["kind"] = schema{"const": k}
		props["apiVersion"] = schema{"const": APIVersion}
		props["spec"] = typeSchema(documents[k].spec, false)
		variants = append(variants, env)
	}
	return json.Marshal(schema{"$schema": "https://json-schema.org/draft/2020-12/schema", "oneOf": variants})
}

func typeSchema(t reflect.Type, partial bool) schema {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		properties := schema{}
		var required []string
		for _, f := range fields(t) {
			choices := f.choices
			if explicit := f.Tag.Get("explicit"); partial && explicit != "" {
				if explicit == "*" {
					continue
				}
				except := strings.Split(explicit, ",")
				choices = slices.DeleteFunc(slices.Clone(choices), func(s string) bool { return slices.Contains(except, s) })
			}
			property := typeSchema(f.Type, partial)
			if strings.HasSuffix(f.name, "Refs") {
				property["uniqueItems"] = true
			}
			if len(choices) > 0 {
				property["enum"] = choices
			}
			if f.optional {
				property = schema{"anyOf": []schema{property, {"type": "null"}}}
			} else if !partial {
				required = append(required, f.name)
			}
			properties[f.name] = property
		}
		obj := schema{"type": "object", "properties": properties, "additionalProperties": false}
		if len(required) > 0 {
			obj["required"] = required
		}
		return obj
	case reflect.Slice:
		return schema{"type": "array", "items": typeSchema(t.Elem(), partial)}
	case reflect.Map:
		if t == reflect.TypeFor[map[Kind]map[string]any]() {
			kinds := schema{}
			for k, doc := range documents {
				if k != Environment && doc.location == Input {
					kinds[string(k)] = typeSchema(doc.spec, true)
				}
			}
			return schema{"type": "object", "properties": kinds, "additionalProperties": false}
		}
		return schema{"type": "object", "additionalProperties": typeSchema(t.Elem(), partial)}
	case reflect.String:
		return schema{"type": "string"}
	case reflect.Bool:
		return schema{"type": "boolean"}
	case reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint32, reflect.Uint64:
		return schema{"type": "integer"}
	case reflect.Float64:
		return schema{"type": "number"}
	case reflect.Interface:
		return schema{}
	default:
		panic("unsupported API field type " + t.String())
	}
}
