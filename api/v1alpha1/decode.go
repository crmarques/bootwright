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
	return materialize(docs, nil, nil)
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
				if err := (reader{}).readValue(v, nil, reflect.ValueOf(&doc.Metadata).Elem(), "metadata", false); err != nil {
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
		if doc.Kind == SessionAccessPolicy {
			if err := rejectPolicyNull(root, "document"); err != nil {
				return nil, err
			}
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

// Policy never inherits from an Environment. Reject nulls before optional
// fields lose the distinction between an omission and a deliberate null.
func rejectPolicyNull(n *yaml.Node, path string) error {
	if n.Tag == "!!null" {
		return invalid(n, path, "null is forbidden in controller policy")
	}
	for i, v := range n.Content {
		var child string
		if n.Kind == yaml.MappingNode {
			if i%2 == 0 {
				continue
			}
			child = path + "." + n.Content[i-1].Value
		} else {
			child = fmt.Sprintf("%s[%d]", path, i)
		}
		if err := rejectPolicyNull(v, child); err != nil {
			return err
		}
	}
	return nil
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
	return &InputIssue{Code: "input.invalid", Line: node.Line, Column: node.Column, Field: path, Reason: reason}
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

// A validator that checks a nested value can identify the precise field
// without including any submitted value in its diagnostic.
type fieldFailure struct{ code, path, reason string }

func (v fieldFailure) Error() string { return v.path + ": " + v.reason }

type violation struct{ path, reason string }

func (v violation) Error() string { return v.path + ": " + v.reason }

type reader struct {
	origins           map[string]FieldOrigin
	file, environment string
	kind              Kind
	inherited         bool
}

func (r reader) record(n *yaml.Node, path string) {
	if r.origins == nil {
		return
	}
	source := FieldOrigin{File: r.file, Line: n.Line, Column: n.Column, Path: path, Suppressed: n.Tag == "!!null"}
	if r.inherited {
		source.File = r.environment
		source.Path = "spec.defaults." + string(r.kind) + strings.TrimPrefix(path, "spec")
		source.Inherited = true
	}
	r.origins[path] = source
}

// Open native payloads keep their own field names and list indices.
func (r reader) recordChildren(n *yaml.Node, path string) {
	if r.origins == nil {
		return
	}
	for i := 0; i < len(n.Content); i++ {
		var child string
		if n.Kind == yaml.MappingNode {
			child = fmt.Sprintf("%s[%q]", path, n.Content[i].Value)
			i++
		} else {
			child = fmt.Sprintf("%s[%d]", path, i)
		}
		item := n.Content[i]
		r.record(item, child)
		r.recordChildren(item, child)
	}
}

func (r reader) diagnostic(n *yaml.Node, path string, err error) error {
	message, code := err.Error(), "input.invalid"
	switch problem := err.(type) {
	case violation:
		path, message = problem.path, problem.reason
	case fieldFailure:
		code, path, message = problem.code, problem.path, problem.reason
	}
	source, ok := r.origins[path]
	if !ok {
		source = FieldOrigin{File: r.file, Path: path, Line: n.Line, Column: n.Column}
	}
	if source.Inherited {
		message = fmt.Sprintf("%s %s inherits this field: %s", r.file, path, message)
	}
	return &InputIssue{Code: code, File: source.File, Line: source.Line, Column: source.Column, Field: source.Path, Reason: message}
}

// readValue follows declared struct fields exactly. yaml.v3's implicit string
// conversions and encoding/json's case-insensitive matches are both unwanted.
func (r reader) readValue(n, defaults *yaml.Node, v reflect.Value, path string, partial bool) error {
	if v.Kind() == reflect.Pointer {
		v.Set(reflect.New(v.Type().Elem()))
		v = v.Elem()
	}
	r.record(n, path)
	if err := r.assign(n, defaults, v, path, partial); err != nil {
		return err
	}
	if !partial && v.CanAddr() {
		if check, ok := v.Addr().Interface().(validator); ok {
			if err := check.validate(); err != nil {
				if _, ok := check.(*ProjectAccess); ok {
					err = fieldFailure{"engine.invalid", path, err.Error()}
				}
				return r.diagnostic(n, path, err)
			}
		}
	}
	return nil
}

func (r reader) assign(n, defaults *yaml.Node, v reflect.Value, path string, partial bool) error {
	switch v.Kind() {
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return invalid(n, path, "expected an object")
		}
		return r.readStruct(n, defaults, v, path, partial)
	case reflect.Slice:
		if n.Kind != yaml.SequenceNode {
			return invalid(n, path, "expected a list")
		}
		v.Set(reflect.MakeSlice(v.Type(), len(n.Content), len(n.Content)))
		var problems []error
		for i, item := range n.Content {
			if err := r.readValue(item, nil, v.Index(i), fmt.Sprintf("%s[%d]", path, i), partial); err != nil {
				problems = append(problems, err)
			}
		}
		return errors.Join(problems...)
	case reflect.Map:
		if n.Kind != yaml.MappingNode {
			return invalid(n, path, "expected a map")
		}
		v.Set(reflect.MakeMap(v.Type()))
		for i := 0; i < len(n.Content); i += 2 {
			key, item := n.Content[i].Value, n.Content[i+1]
			value := reflect.New(v.Type().Elem()).Elem()
			if err := r.readValue(item, nil, value, fmt.Sprintf("%s[%q]", path, key), partial); err != nil {
				return invalid(item, path+"[]", "invalid map entry")
			}
			v.SetMapIndex(reflect.ValueOf(key).Convert(v.Type().Key()), value)
		}
	case reflect.Interface:
		// Only fields explicitly declared as provider or package data are open.
		r.recordChildren(n, path)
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

func (r reader) readStruct(n, defaults *yaml.Node, v reflect.Value, path string, partial bool) error {
	fs := fields(v.Type())
	var problems []error
	for i := 0; i < len(n.Content); i += 2 {
		key := n.Content[i]
		if !slices.ContainsFunc(fs, func(f field) bool { return f.name == key.Value }) {
			if v.Type() == reflect.TypeFor[CephDashboardOptions]() {
				problems = append(problems, &InputIssue{Code: "ceph.invalid", Field: path, Line: key.Line, Column: key.Column, Reason: "unsupported public dashboard option"})
			} else {
				problems = append(problems, invalid(key, path, "unknown field"))
			}
		}
	}
	for _, f := range fs {
		value, fallback := member(n, f.name), member(defaults, f.name)
		fieldPath := path + "." + f.name
		child := r
		if value == nil && fallback != nil && f.Tag.Get("arm") != "true" {
			child.inherited = true
			value, fallback = fallback, nil
		}
		if value != nil && partial && f.Tag.Get("explicit") == "*" {
			problems = append(problems, invalid(value, fieldPath, "sensitive setting requires an explicit declaration"))
			continue
		}
		if value != nil && value.Tag == "!!null" {
			child.record(value, fieldPath)
		}
		if value == nil || value.Tag == "!!null" {
			if !f.optional && (!partial || value != nil) {
				problems = append(problems, invalid(n, fieldPath, "required field is missing"))
			}
			continue
		}
		// Sensitive effects must be visible at their declaration (OBJECTS-26).
		if explicit := f.Tag.Get("explicit"); partial && explicit != "" &&
			(explicit == "*" || slices.Contains(strings.Split(explicit, ","), value.Value)) {
			problems = append(problems, invalid(value, fieldPath, "sensitive setting requires an explicit declaration"))
			continue
		}
		if v.Type() == reflect.TypeFor[BuildTools]() && !ValidBuildToolSelector(value.Value) {
			problems = append(problems, invalid(value, fieldPath, "expected a quoted tool version"))
			continue
		}
		if v.Type() == reflect.TypeFor[OSRepository]() && f.name == "gpgKeyURL" && value.Value == "" {
			problems = append(problems, &InputIssue{Code: "os.invalid", Field: fieldPath, Line: value.Line, Column: value.Column, Reason: "expected an absolute HTTPS URL"})
			continue
		}
		if (f.name == "name" || strings.HasSuffix(f.name, "Ref")) && value.Tag == "!!str" && strings.TrimSpace(value.Value) == "" {
			problems = append(problems, invalid(value, fieldPath, "empty name or reference"))
			continue
		}
		if f.choices != nil && !slices.Contains(f.choices, value.Value) {
			problems = append(problems, invalid(value, fieldPath, "value outside allowed set"))
			continue
		}
		target := v.FieldByIndex(f.Index)
		if err := child.readValue(value, fallback, target, fieldPath, partial); err != nil {
			problems = append(problems, err)
			continue
		}
		if strings.HasSuffix(f.name, "Refs") {
			refs, ok := target.Interface().([]string)
			if !ok {
				problems = append(problems, invalid(value, fieldPath, "expected reference list"))
				continue
			}
			seen := make(map[string]bool, len(refs))
			for _, ref := range refs {
				if strings.TrimSpace(ref) == "" {
					problems = append(problems, invalid(value, fieldPath, "empty reference"))
					continue
				}
				if seen[ref] {
					problems = append(problems, invalid(value, fieldPath, "duplicate reference"))
					continue
				}
				seen[ref] = true
			}
		}
	}
	return errors.Join(problems...)
}
