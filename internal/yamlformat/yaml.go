// Package yamlformat writes Bootwright documents using specs/api/yaml.md.
package yamlformat

import (
	"bytes"
	"cmp"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Marshal writes one document from JSON-tagged Bootwright structs and
// string-keyed data. Callers select and redact public fields before encoding.
func Marshal(value any) ([]byte, error) {
	root, err := Node(value)
	if err != nil {
		return nil, err
	}
	return MarshalNode(root)
}

// Node returns the ordered public fields used by document and text views.
func Node(value any) (*yaml.Node, error) { return node(reflect.ValueOf(value), 0) }

// MarshalNode formats an already typed and redacted tree, preserving explicit
// scalar styles required by native inspection and CLI output.
func MarshalNode(root *yaml.Node) ([]byte, error) {
	if root == nil {
		return nil, fmt.Errorf("missing YAML document")
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}

	// Use positions from the actual layout. Looking for dashes or keys in
	// text would mistake the contents of multiline strings for structure.
	var doc yaml.Node
	if err := yaml.Unmarshal(buf.Bytes(), &doc); err != nil {
		return nil, err
	}
	lines := bytes.Split(buf.Bytes(), []byte("\n"))
	sections(doc.Content[0], false, func(line int) {
		lines[line-1] = append([]byte{'\n'}, lines[line-1]...)
	})
	return bytes.Join(lines, []byte("\n")), nil
}

// Build nodes directly. A JSON intermediate would turn 1.0 into an integer
// in untyped package inputs and native provider data.
func node(v reflect.Value, depth int) (*yaml.Node, error) {
	// Match the API's limit on document depth. Pointers and interfaces
	// are transparent in YAML, but cycles in either must also terminate.
	const maxDepth = 128
	for i := 0; v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface; i++ {
		if i == maxDepth {
			return nil, fmt.Errorf("excessive YAML indirection")
		}
		v = v.Elem()
	}
	if depth > maxDepth {
		return nil, fmt.Errorf("excessive YAML nesting")
	}
	if !v.IsValid() || (v.Kind() == reflect.Map || v.Kind() == reflect.Slice) && v.IsNil() {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	}
	if v.Type() == reflect.TypeFor[time.Time]() {
		return stringNode(v.Interface().(time.Time).Format(time.RFC3339Nano))
	}
	n := new(yaml.Node)
	switch v.Kind() {
	case reflect.Struct:
		n.Kind = yaml.MappingNode
		for _, field := range reflect.VisibleFields(v.Type()) {
			name, option, _ := strings.Cut(field.Tag.Get("json"), ",")
			if !field.IsExported() || field.Anonymous || name == "-" || name == "" {
				continue
			}
			value, err := v.FieldByIndexErr(field.Index)
			if err != nil || omit(value, option) {
				continue
			}
			if err := addField(n, name, value, depth); err != nil {
				return nil, err
			}
		}
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return nil, fmt.Errorf("YAML requires string keys")
		}
		n.Kind = yaml.MappingNode
		keys := v.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int { return cmp.Compare(a.String(), b.String()) })
		for _, k := range keys {
			if err := addField(n, k.String(), v.MapIndex(k), depth); err != nil {
				return nil, err
			}
		}
	case reflect.Slice, reflect.Array:
		n.Kind = yaml.SequenceNode
		for i := 0; i < v.Len(); i++ {
			item, err := node(v.Index(i), depth+1)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, item)
		}
	case reflect.Float32, reflect.Float64:
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("expected a finite number")
		}
		n.Kind, n.Tag, n.Value = yaml.ScalarNode, "!!float", strconv.FormatFloat(f, 'g', -1, v.Type().Bits())
		if !strings.Contains(n.Value, ".") {
			mantissa, exponent, _ := strings.Cut(n.Value, "e")
			n.Value = mantissa + ".0"
			if exponent != "" {
				n.Value += "e" + exponent
			}
		}
	case reflect.String:
		return stringNode(v.String())
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return n, n.Encode(v.Interface())
	default:
		return nil, fmt.Errorf("unsupported YAML type %s", v.Type())
	}
	return n, nil
}

func omit(v reflect.Value, option string) bool {
	switch option {
	case "omitzero":
		return v.IsZero()
	case "omitempty":
		switch v.Kind() {
		case reflect.Slice, reflect.Map, reflect.Array:
			return v.Len() == 0
		case reflect.Struct:
			return false
		}
		return v.IsZero()
	}
	return false
}

func addField(n *yaml.Node, name string, value reflect.Value, depth int) error {
	key, err := stringNode(name)
	if err != nil {
		return err
	}
	child, err := node(value, depth+1)
	if err != nil {
		return err
	}
	n.Content = append(n.Content, key, child)
	return nil
}

func stringNode(s string) (*yaml.Node, error) {
	n := new(yaml.Node)
	// A blank line after a keep-chomp literal (|+) becomes part of its
	// value. Quote it, tabs and non-LF breaks to preserve the exact string.
	if s == "\n" || strings.HasSuffix(s, "\n\n") || strings.ContainsAny(s, "\t\r\u0085\u2028\u2029") {
		n.Kind, n.Tag, n.Value, n.Style = yaml.ScalarNode, "!!str", s, yaml.DoubleQuotedStyle
		return n, nil
	}
	return n, n.Encode(s)
}

func multiline(item *yaml.Node) bool {
	size := len(item.Content)
	if item.Kind == yaml.MappingNode {
		size /= 2
	}
	return size > 1 || slices.ContainsFunc(item.Content, func(child *yaml.Node) bool {
		return len(child.Content) > 0
	})
}

// A target set or label expression is one selection, whatever the field
// order. Larger records can use the same keys for independent sections.
func compactSelection(fields []*yaml.Node) bool {
	if len(fields) != 4 && len(fields) != 6 {
		return false
	}
	keys := make([]string, len(fields)/2)
	for i := range keys {
		keys[i] = fields[2*i].Value
	}
	slices.Sort(keys)
	return slices.Equal(keys, []string{"kind", "names"}) ||
		slices.Equal(keys, []string{"kind", "selector"}) ||
		slices.Equal(keys, []string{"key", "operator", "values"})
}

func sections(n *yaml.Node, listItem bool, before func(int)) {
	previous := false
	switch n.Kind {
	case yaml.MappingNode:
		c := n.Content
		compact := listItem || compactSelection(c)
		identity := len(c) >= 6 && c[0].Value == "apiVersion" && c[2].Value == "kind" && c[4].Value == "metadata"
		for i := 0; i < len(c); i += 2 {
			key, value := c[i], c[i+1]
			block := len(value.Content) > 0
			if i > 0 && (previous || block) && !compact && !(identity && i == 4) {
				before(key.Line)
			}
			sections(value, false, before)
			previous = block
		}
	case yaml.SequenceNode:
		for i, item := range n.Content {
			block := multiline(item)
			if i > 0 && (previous || block) {
				before(item.Line)
			}
			sections(item, true, before)
			previous = block
		}
	}
}
