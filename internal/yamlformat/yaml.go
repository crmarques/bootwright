// Package yamlformat writes Bootwright documents using specs/api/yaml.md.
package yamlformat

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Marshal writes one document. The value is plain data, or a struct with YAML tags. The keys of a map are sorted.
func Marshal(value any) ([]byte, error) {
	root, err := Node(value)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := errors.Join(enc.Encode(root), enc.Close()); err != nil {
		return nil, err
	}

	// The places come from a second reading: a line of a long text can look like a key or a dash.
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

// Node gives a value as a tree.
func Node(value any) (*yaml.Node, error) {
	n := new(yaml.Node)
	switch v := value.(type) {
	case map[string]any:
		return n, fields(n, v)
	case map[string]string:
		return n, fields(n, v)
	case []any:
		n.Kind = yaml.SequenceNode
		for _, item := range v {
			child, err := Node(item)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, child)
		}
		return n, nil
	case float64: // the package would write 1.0 as the integer 1
		text := strconv.FormatFloat(v, 'g', -1, 64)
		if !strings.Contains(text, ".") {
			whole, exponent, _ := strings.Cut(text, "e")
			if text = whole + ".0"; exponent != "" {
				text += "e" + exponent
			}
		}
		n.Kind, n.Tag, n.Value = yaml.ScalarNode, "!!float", text
		return n, nil
	case string:
		// A blank line at the end of a literal text becomes a part of it. So such a text gets quotes, and also one with
		// a tab or a line break of another kind.
		if v == "\n" || strings.HasSuffix(v, "\n\n") || strings.ContainsAny(v, "\t\r\u0085\u2028\u2029") {
			n.Kind, n.Tag, n.Value, n.Style = yaml.ScalarNode, "!!str", v, yaml.DoubleQuotedStyle
			return n, nil
		}
	}
	return n, n.Encode(value)
}

func fields[V any](n *yaml.Node, all map[string]V) error {
	n.Kind = yaml.MappingNode
	for _, name := range slices.Sorted(maps.Keys(all)) {
		key, err := Node(name)
		if err != nil {
			return err
		}
		value, err := Node(all[name])
		if err != nil {
			return err
		}
		n.Content = append(n.Content, key, value)
	}
	return nil
}

// Multiline says whether a list entry has several fields or a block below it (YAML-5).
func Multiline(item *yaml.Node) bool {
	size := len(item.Content)
	if item.Kind == yaml.MappingNode {
		size /= 2
	}
	return size > 1 || slices.ContainsFunc(item.Content, func(child *yaml.Node) bool {
		return len(child.Content) > 0
	})
}

// selection says whether the fields are a target set or an expression for labels. They stay together (YAML-4).
func selection(fields []*yaml.Node) bool {
	var names []string
	for i := 0; i < len(fields); i += 2 {
		names = append(names, fields[i].Value)
	}
	slices.Sort(names)
	return slices.Contains([]string{"kind names", "kind selector", "key operator values"}, strings.Join(names, " "))
}

// sections calls before with each line that gets a blank line above it.
func sections(n *yaml.Node, listItem bool, before func(int)) {
	previous := false
	switch n.Kind {
	case yaml.MappingNode:
		c := n.Content
		compact := listItem || selection(c)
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
			block := Multiline(item)
			if i > 0 && (previous || block) {
				before(item.Line)
			}
			sections(item, true, before)
			previous = block
		}
	}
}
