package yamltext

import (
	"bytes"
	"errors"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/fail"
	"go.yaml.in/yaml/v3"
)

const (
	MaxBytes     = 1 << 20 // INPUT-5
	maxDocuments = 256
	maxNodes     = 100_000
	maxDepth     = 64
)

// Document is one YAML document of a file.
type Document struct {
	File string
	Root *Node
}

type Kind int

const (
	Scalar Kind = iota
	Map
	List
)

// Node is one value with its place. Line and Column start at 1, and a column counts characters.
type Node struct {
	Kind         Kind
	Line, Column int
	Scalar       any     // of a Scalar: string, int64, float64, bool or nil
	Fields       []Field // of a Map, in the order of the file
	Items        []*Node // of a List

	style yaml.Style
	raw   string // of a Scalar: the text without quotes and folding
	start int    // the byte where it begins
}

// Field is one key of a map with its value.
type Field struct {
	Name  string
	Key   *Node
	Value *Node
}

// Value gives the node as plain values: map[string]any, []any and scalars.
func (n *Node) Value() any {
	switch n.Kind {
	case Map:
		fields := make(map[string]any, len(n.Fields))
		for _, f := range n.Fields {
			fields[f.Name] = f.Value.Value()
		}
		return fields
	case List:
		items := make([]any, len(n.Items))
		for i, item := range n.Items {
			items[i] = item.Value()
		}
		return items
	}
	return n.Scalar
}

// Raw gives the text of a scalar as the file has it, without quotes and folding: `4.20` stays `4.20`.
func (n *Node) Raw() string { return n.raw }

// Field gives the value of a key, or nil.
func (n *Node) Field(name string) *Node {
	if f := n.field(name); f != nil {
		return f.Value
	}
	return nil
}

func (n *Node) field(name string) *Field {
	for i := range n.Fields {
		if n.Fields[i].Name == name {
			return &n.Fields[i]
		}
	}
	return nil
}

// Find gives the node at a path below this one, or nil.
func (n *Node) Find(path string) *Node {
	steps, err := Split(path)
	if err != nil {
		return nil
	}
	for _, s := range steps {
		if n = n.step(s); n == nil {
			return nil
		}
	}
	return n
}

func (n *Node) step(s Step) *Node {
	if !s.List {
		return n.Field(s.Key)
	}
	for i, item := range n.Items {
		if s.Match == nil && i == s.Index || s.Match != nil && s.matches(item.scalar) {
			return item
		}
	}
	return nil
}

func (n *Node) scalar(field string) (any, bool) {
	value := n.Field(field)
	if value == nil || value.Kind != Scalar {
		return nil, false
	}
	return value.Scalar, true
}

// Place gives the line of a path: that of the key or entry, or when nothing stands there, of the nearest thing above it.
func (n *Node) Place(path string) int {
	line := n.Line
	steps, _ := Split(path)
	for _, s := range steps {
		if f := n.field(s.Key); f != nil && !s.List {
			n, line = f.Value, f.Key.Line
		} else if n = n.step(s); n != nil {
			line = n.Line
		} else {
			break
		}
	}
	return line
}

// Parse reads all documents of a file. An empty document has a Root with the value nil.
func Parse(file string, data []byte) ([]*Document, error) {
	p := parser{file: file, data: data}
	if !p.readable() {
		return nil, p.found.Err()
	}
	p.lines = []int{0}
	for i, b := range data {
		if b == '\n' {
			p.lines = append(p.lines, i+1)
		}
	}
	var docs []*Document
	for decoder := yaml.NewDecoder(bytes.NewReader(data)); ; {
		var raw yaml.Node
		if err := decoder.Decode(&raw); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			p.syntax(err)
			break
		}
		if len(docs) == maxDocuments {
			p.wrong(raw.Line, "the file holds more than %d documents", maxDocuments)
			break
		}
		root := p.convert(raw.Content[0], 0)
		docs = append(docs, &Document{File: file, Root: root})
		if p.nodes > maxNodes {
			break
		}
	}
	if err := p.found.Err(); err != nil {
		return nil, err
	}
	return docs, nil
}

type parser struct {
	file  string
	data  []byte
	lines []int // the byte where each line begins
	last  struct{ line, column, at int }
	nodes int
	found fail.List
}

func (p *parser) wrong(line int, format string, args ...any) {
	e := fail.New("input.invalid", format, args...)
	e.File, e.Line = p.file, line
	p.found = append(p.found, e)
}

// readable refuses what makes a line or a column ambiguous, before the YAML reader sees it.
func (p *parser) readable() bool {
	if len(p.data) > MaxBytes {
		p.wrong(0, "the file is larger than %d MiB", MaxBytes>>20)
		return false
	}
	if bytes.HasPrefix(p.data, []byte("\xef\xbb\xbf")) {
		p.wrong(1, "the file starts with a byte order mark: save it as UTF-8 without one")
		return false
	}
	line := 1
	for i := 0; i < len(p.data); {
		r, size := utf8.DecodeRune(p.data[i:])
		next := i + size
		switch {
		case r == utf8.RuneError && size == 1:
			p.wrong(line, "the file is not valid UTF-8")
			return false
		case r == '\n':
			line++
		case r == '\r' && next < len(p.data) && p.data[next] == '\n', r == '\t':
		case r < 0x20, r >= 0x7f && r <= 0x9f, r == '\u2028', r == '\u2029', r == '\ufeff', r == '\ufffe', r == '\uffff':
			p.wrong(line, "the line holds a control character (U+%04X)", r)
			return false
		}
		i = next
	}
	return true
}

func (p *parser) convert(raw *yaml.Node, depth int) *Node {
	n := &Node{Line: raw.Line, Column: raw.Column, style: raw.Style, raw: raw.Value, start: p.offset(raw)}
	if p.nodes++; p.nodes > maxNodes {
		if p.nodes == maxNodes+1 {
			p.wrong(raw.Line, "the file holds more than %d values", maxNodes)
		}
		return n
	}
	if depth > maxDepth {
		p.wrong(raw.Line, "the values are nested deeper than %d levels", maxDepth)
		return n
	}
	// The reader drops a lone `!`, but the text of the node still begins with it.
	switch {
	case raw.Kind == yaml.AliasNode, raw.Anchor != "":
		p.wrong(raw.Line, "anchors and aliases are not allowed: write the value in full")
		return n
	case raw.Style&yaml.TaggedStyle != 0, n.start < len(p.data) && p.data[n.start] == '!':
		p.wrong(raw.Line, "a YAML tag is not allowed: write the value without `!`")
		return n
	}
	switch raw.Kind {
	case yaml.MappingNode:
		n.Kind = Map
		first := map[string]int{}
		for i := 0; i < len(raw.Content); i += 2 {
			key := p.convert(raw.Content[i], depth+1)
			name, text := key.Scalar.(string)
			switch line := first[name]; {
			case raw.Content[i].Tag == "!!merge":
				p.wrong(key.Line, "the merge key `<<` is not allowed: write the fields in full")
				continue
			case key.Kind != Scalar || !text:
				p.wrong(key.Line, "a key must be a text: put it in quotes")
				continue
			case line != 0:
				p.wrong(key.Line, "the key `%s` stands twice, first on line %d", name, line)
				continue
			}
			first[name] = key.Line
			n.Fields = append(n.Fields, Field{Name: name, Key: key, Value: p.convert(raw.Content[i+1], depth+1)})
		}
	case yaml.SequenceNode:
		n.Kind = List
		for _, item := range raw.Content {
			n.Items = append(n.Items, p.convert(item, depth+1))
		}
	default:
		value, problem := scalar(raw)
		if problem != "" {
			p.wrong(raw.Line, "%s", problem)
		}
		n.Scalar = value
	}
	return n
}

// offset gives the byte where a node begins. The reader counts characters.
func (p *parser) offset(raw *yaml.Node) int {
	if raw.Line < 1 || raw.Line > len(p.lines) {
		return len(p.data)
	}
	// Nodes come in the order of the file. Counting on from the last one keeps a long line cheap.
	if p.last.line != raw.Line || p.last.column > raw.Column {
		p.last.line, p.last.column, p.last.at = raw.Line, 1, p.lines[raw.Line-1]
	}
	for ; p.last.column < raw.Column; p.last.column++ {
		_, size := utf8.DecodeRune(p.data[p.last.at:])
		p.last.at += size
	}
	return p.last.at
}

var (
	integer = regexp.MustCompile(`^[-+]?(0|[1-9][0-9]*)$`)
	decimal = regexp.MustCompile(`^[-+]?(0|[1-9][0-9]*)?(\.[0-9]*)?([eE][-+]?[0-9]+)?$`)
)

// scalar gives the value of a scalar, or why it has none.
func scalar(raw *yaml.Node) (any, string) {
	const quoted = yaml.SingleQuotedStyle | yaml.DoubleQuotedStyle | yaml.LiteralStyle | yaml.FoldedStyle
	if raw.Style&quoted != 0 {
		return raw.Value, ""
	}
	switch raw.Tag {
	case "!!null":
		return nil, ""
	case "!!bool":
		return strings.EqualFold(raw.Value, "true"), ""
	case "!!int", "!!float":
		if integer.MatchString(raw.Value) {
			if value, err := strconv.ParseInt(raw.Value, 10, 64); err == nil {
				return value, ""
			}
			return nil, "the number is too large"
		}
		if value, err := strconv.ParseFloat(raw.Value, 64); err == nil && decimal.MatchString(raw.Value) && !math.IsInf(value, 0) {
			return value, ""
		}
		return nil, "YAML versions read this number differently, for example one with a leading zero, `_` or `0x`: " +
			"write it as a decimal number, or put it in quotes when it is a text"
	}
	return raw.Value, ""
}

// lateProblems are reported by the YAML reader one line above the place where it stopped.
var lateProblems = map[string]bool{
	"did not find expected <document start>": true,
	"did not find expected node content":     true,
	"did not find expected '-' indicator":    true,
	"did not find expected key":              true,
	"did not find expected ',' or ']'":       true,
	"did not find expected ',' or '}'":       true,
	"found undefined tag handle":             true,
	"found incompatible YAML document":       true,
}

// syntax reports an error of the YAML reader. Its messages hold no text of the file, except the name of an anchor.
func (p *parser) syntax(err error) {
	reason, line := strings.TrimPrefix(err.Error(), "yaml: "), 1 // it leaves out the line when that is the first one
	if number, tail, ok := strings.Cut(strings.TrimPrefix(reason, "line "), ": "); ok {
		if n, err := strconv.Atoi(number); err == nil {
			if reason, line = tail, n; lateProblems[reason] {
				line++
			}
		}
	}
	switch {
	case strings.HasPrefix(reason, "unknown anchor"):
		p.wrong(0, "anchors and aliases are not allowed: write the value in full")
	case reason == "found incompatible YAML document":
		p.wrong(line, "the file has a %%YAML directive that is not supported: remove it")
	default:
		p.wrong(line, "this is no valid YAML: %s. Check the indentation, the quotes and the colons here", reason)
	}
}
