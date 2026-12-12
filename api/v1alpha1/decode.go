package v1alpha1

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Decode reads a single YAML or JSON file from any API location. Only a file
// containing exclusively Secret declarations can contain multiple documents.
// For input files with environment defaults use DecodeBlueprint.
func Decode(data []byte) ([]Object, error) {
	docs, err := parse(data)
	if err != nil {
		return nil, err
	}
	return materialize(docs, nil)
}

type document struct {
	Object
	spec *yaml.Node
	file string
}

func parse(data []byte) ([]document, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var out []document
	for {
		var tree yaml.Node
		err := decoder.Decode(&tree)
		if err == io.EOF {
			break
		}
		// A parser error may contain parts of the submitted value.
		if err != nil || len(tree.Content) != 1 {
			return nil, fmt.Errorf("document %d: malformed YAML", len(out)+1)
		}
		root := tree.Content[0]
		if err := checkTree(root, 0); err != nil {
			return nil, err
		}
		if root.Kind != yaml.MappingNode {
			return nil, invalid(root, "document", "expected an object")
		}
		var doc document
		for i := 0; i < len(root.Content); i += 2 {
			k, v := root.Content[i], root.Content[i+1]
			switch k.Value {
			case "apiVersion":
				if v.Tag != "!!str" || v.Value != APIVersion {
					return nil, invalid(v, "apiVersion", "unsupported version")
				}
				doc.APIVersion = APIVersion
			case "kind":
				if v.Tag != "!!str" || Kind(v.Value).Location() == "" {
					return nil, invalid(v, "kind", "unknown kind")
				}
				doc.Kind = Kind(v.Value)
			case "metadata":
				if err := readValue(v, nil, reflect.ValueOf(&doc.Metadata).Elem(), "metadata", false); err != nil {
					return nil, err
				}
				if !validName(doc.Metadata.Name) {
					return nil, invalid(v, "metadata.name", "invalid DNS label")
				}
				if err := validateLabels(doc.Metadata.Labels); err != nil {
					return nil, invalid(v, "metadata.labels", err.Error())
				}
			case "spec":
				if v.Kind != yaml.MappingNode {
					return nil, invalid(v, "spec", "expected an object")
				}
				doc.spec = v
			default:
				return nil, invalid(k, "document", "unknown field")
			}
		}
		if doc.Kind == "" || doc.APIVersion == "" || doc.Metadata.Name == "" || doc.spec == nil {
			return nil, invalid(root, "document", "apiVersion, kind, metadata and spec are required")
		}
		if len(out) > 0 && (doc.Kind != Secret || out[0].Kind != Secret) {
			return nil, invalid(root, "kind", "only Secrets may share a file")
		}
		out = append(out, doc)
	}
	if len(out) == 0 {
		return nil, errors.New("empty input file")
	}
	return out, nil
}

// Validate the syntax tree before following any aliases or decoding open
// provider documents. Duplicate detection must precede conversion to maps.
func checkTree(n *yaml.Node, depth int) error {
	if depth > 128 {
		return invalid(n, "document", "excessive nesting")
	}
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return invalid(n, "document", "anchors and aliases are forbidden")
	}
	switch n.Kind {
	case yaml.MappingNode:
		if n.Tag != "!!map" {
			return invalid(n, "document", "invalid mapping tag")
		}
	case yaml.SequenceNode:
		if n.Tag != "!!seq" {
			return invalid(n, "document", "invalid list tag")
		}
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!str":
		case "!!int", "!!bool", "!!null":
			if n.Style&yaml.TaggedStyle != 0 {
				var scalar any
				if n.Decode(&scalar) != nil {
					return invalid(n, "document", "invalid tagged scalar")
				}
			}
		case "!!float":
			var f float64
			if n.Decode(&f) != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return invalid(n, "document", "expected a finite number")
			}
		default:
			return invalid(n, "document", "unsupported YAML tag or merge key")
		}
	default:
		return invalid(n, "document", "invalid YAML node")
	}
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || seen[key.Value] {
				return invalid(key, "document", "non-string or duplicate key")
			}
			seen[key.Value] = true
		}
	}
	for _, child := range n.Content {
		if err := checkTree(child, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func invalid(node *yaml.Node, path, reason string) error {
	return fmt.Errorf("line %d, %s: %s", node.Line, path, reason)
}

func member(node *yaml.Node, name string) *yaml.Node {
	if node == nil {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == name {
			return node.Content[i+1]
		}
	}
	return nil
}

type field struct {
	reflect.StructField
	name     string
	optional bool
	choices  []string
}

// The decoder and the JSON Schema share the same closed field sets.
func fields(t reflect.Type) []field {
	var out []field
	for _, f := range reflect.VisibleFields(t) {
		if !f.IsExported() || f.Anonymous {
			continue
		}
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		entry := field{StructField: f, name: name, optional: opts != ""}
		if enum := f.Tag.Get("enum"); enum != "" {
			entry.choices = strings.Split(enum, ",")
		}
		out = append(out, entry)
	}
	return out
}

type validator interface{ validate() error }

// readValue follows declared struct fields exactly. yaml.v3's implicit string
// conversions and encoding/json's case-insensitive matches are both unwanted.
func readValue(n, defaults *yaml.Node, v reflect.Value, path string, partial bool) error {
	if v.Kind() == reflect.Pointer {
		v.Set(reflect.New(v.Type().Elem()))
		v = v.Elem()
	}
	if err := assign(n, defaults, v, path, partial); err != nil {
		return err
	}
	if !partial && v.CanAddr() {
		if check, ok := v.Addr().Interface().(validator); ok {
			if err := check.validate(); err != nil {
				return invalid(n, path, err.Error())
			}
		}
	}
	return nil
}

func assign(n, defaults *yaml.Node, v reflect.Value, path string, partial bool) error {
	switch v.Kind() {
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return invalid(n, path, "expected an object")
		}
		return readStruct(n, defaults, v, path, partial)
	case reflect.Slice:
		if n.Kind != yaml.SequenceNode {
			return invalid(n, path, "expected a list")
		}
		v.Set(reflect.MakeSlice(v.Type(), len(n.Content), len(n.Content)))
		for i, item := range n.Content {
			if err := readValue(item, nil, v.Index(i), fmt.Sprintf("%s[%d]", path, i), partial); err != nil {
				return err
			}
		}
	case reflect.Map:
		if n.Kind != yaml.MappingNode {
			return invalid(n, path, "expected a map")
		}
		v.Set(reflect.MakeMap(v.Type()))
		for i := 0; i < len(n.Content); i += 2 {
			key, item := n.Content[i].Value, n.Content[i+1]
			value := reflect.New(v.Type().Elem()).Elem()
			if err := readValue(item, nil, value, path+"[]", partial); err != nil {
				return err
			}
			v.SetMapIndex(reflect.ValueOf(key).Convert(v.Type().Key()), value)
		}
	case reflect.Interface:
		// Only fields explicitly declared as provider or package data are open.
		var x any
		if err := n.Decode(&x); err != nil {
			return invalid(n, path, "invalid data")
		}
		if x != nil {
			v.Set(reflect.ValueOf(x))
		}
	case reflect.String:
		if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
			return invalid(n, path, "expected a string")
		}
		v.SetString(n.Value)
	case reflect.Bool:
		if n.Tag != "!!bool" || n.Decode(v.Addr().Interface()) != nil {
			return invalid(n, path, "expected a boolean")
		}
	case reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint32, reflect.Uint64:
		if n.Tag != "!!int" || n.Decode(v.Addr().Interface()) != nil {
			return invalid(n, path, "expected an integer in range")
		}
	case reflect.Float64:
		if (n.Tag != "!!float" && n.Tag != "!!int") || n.Decode(v.Addr().Interface()) != nil || math.IsNaN(v.Float()) || math.IsInf(v.Float(), 0) {
			return invalid(n, path, "expected a finite number")
		}
	default:
		return invalid(n, path, "unsupported field type")
	}
	return nil
}

func readStruct(n, defaults *yaml.Node, v reflect.Value, path string, partial bool) error {
	fs := fields(v.Type())
	for i := 0; i < len(n.Content); i += 2 {
		key := n.Content[i]
		if !slices.ContainsFunc(fs, func(f field) bool { return f.name == key.Value }) {
			return invalid(key, path, "unknown field")
		}
	}
	for _, f := range fs {
		value, fallback := member(n, f.name), member(defaults, f.name)
		fieldPath := path + "." + f.name
		if value == nil && fallback != nil {
			value, fallback = fallback, nil
			fieldPath = "spec.defaults." + strings.TrimPrefix(fieldPath, "spec.")
		}
		if value == nil || value.Tag == "!!null" {
			if !f.optional && (!partial || value != nil) {
				return invalid(n, fieldPath, "required field is missing")
			}
			continue
		}
		// Sensitive effects must be visible at their declaration (OBJECTS-26).
		if explicit := f.Tag.Get("explicit"); partial && explicit != "" &&
			(explicit == "*" || slices.Contains(strings.Split(explicit, ","), value.Value)) {
			return invalid(value, fieldPath, "sensitive setting requires an explicit declaration")
		}
		if f.choices != nil && !slices.Contains(f.choices, value.Value) {
			return invalid(value, fieldPath, "value outside allowed set")
		}
		target := v.FieldByIndex(f.Index)
		if err := readValue(value, fallback, target, fieldPath, partial); err != nil {
			return err
		}
		if strings.HasSuffix(f.name, "Refs") {
			refs, ok := target.Interface().([]string)
			if !ok {
				return invalid(value, fieldPath, "expected reference list")
			}
			seen := make(map[string]bool, len(refs))
			for _, ref := range refs {
				if seen[ref] {
					return invalid(value, fieldPath, "duplicate reference")
				}
				seen[ref] = true
			}
		}
	}
	return nil
}
