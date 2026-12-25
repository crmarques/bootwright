package yamltext

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/yamlformat"
	"go.yaml.in/yaml/v3"
)

// Change is one new value of a file, or one that goes.
type Change struct {
	Document int    // the position of the document in the file, from 0
	Path     string // indexes count the entries before every change; the index behind the last entry adds one
	Value    any    // plain values; a map or a list is compared with the present one, and only what differs is written
	Remove   bool
}

// Edit gives the text with the changes. A comment above a removed value stays, because it can belong to more than it.
func Edit(file string, data []byte, changes []Change) ([]byte, error) {
	docs, err := Parse(file, data)
	if err != nil {
		return nil, err
	}
	refuse := func(path string) error {
		e := fail.New("input.invalid", "the value cannot be changed in the text of this file")
		e.File, e.Path, e.Next = file, path, "Change it by hand."
		return e
	}
	wanted := make([]any, len(docs))
	for i, d := range docs {
		wanted[i] = d.Root.Value()
	}
	var steps []Change
	for _, c := range changes {
		if c.Document < 0 || c.Document >= len(docs) {
			return nil, refuse(c.Path)
		}
		if c.Value, err = plain(c.Value); err != nil {
			return nil, refuse(c.Path)
		}
		steps = append(steps, smallest(c, docs[c.Document].Root.Find(c.Path))...)
	}
	// Entries go last and from the end, so that the indexes of the others stay right.
	slices.SortStableFunc(steps, func(a, b Change) int {
		switch {
		case a.Remove && b.Remove:
			return docs[b.Document].start(b.Path) - docs[a.Document].start(a.Path)
		case a.Remove:
			return 1
		case b.Remove:
			return -1
		}
		return 0
	})
	for _, c := range steps {
		if docs, err = Parse(file, data); err != nil {
			return nil, err
		}
		next, ok := apply(data, docs[c.Document].Root, c)
		if !ok {
			return nil, refuse(c.Path)
		}
		parts, err := Split(c.Path)
		if err != nil {
			return nil, refuse(c.Path)
		}
		if wanted[c.Document], ok = change(wanted[c.Document], parts, c); !ok {
			return nil, refuse(c.Path)
		}
		data = next
	}
	if docs, err = Parse(file, data); err != nil || len(docs) != len(wanted) {
		return nil, refuse("")
	}
	for i, d := range docs {
		if !reflect.DeepEqual(d.Root.Value(), wanted[i]) {
			return nil, refuse("")
		}
	}
	return data, nil
}

func (d *Document) start(path string) int {
	if n := d.Root.Find(path); n != nil {
		return n.start
	}
	return 0
}

// smallest breaks a change of a map or a list into changes of the single values that differ.
func smallest(c Change, old *Node) []Change {
	if c.Remove || old == nil {
		return []Change{c}
	}
	if reflect.DeepEqual(old.Value(), c.Value) {
		return nil
	}
	var steps []Change
	below := func(path string, value any, old *Node) {
		steps = append(steps, smallest(Change{Document: c.Document, Path: path, Value: value}, old)...)
	}
	switch value := c.Value.(type) {
	case map[string]any:
		if old.Kind != Map || len(old.Fields) == 0 || len(value) == 0 {
			break
		}
		for _, f := range old.Fields {
			if _, stays := value[f.Name]; !stays {
				steps = append(steps, Change{Document: c.Document, Path: Key(c.Path, f.Name), Remove: true})
			}
		}
		for _, name := range slices.Sorted(maps.Keys(value)) {
			below(Key(c.Path, name), value[name], old.Field(name))
		}
		return steps
	case []any:
		if old.Kind != List || len(old.Items) == 0 || len(value) == 0 {
			break
		}
		// Entries that are equal keep their text, so an entry that goes in the middle takes no comment of another one.
		kept := 0
		for _, item := range old.Items {
			if kept < len(value) && reflect.DeepEqual(item.Value(), value[kept]) {
				kept++
			}
		}
		if len(value) < len(old.Items) && kept == len(value) {
			next := 0
			for i, item := range old.Items {
				if next < len(value) && reflect.DeepEqual(item.Value(), value[next]) {
					next++
				} else {
					steps = append(steps, Change{Document: c.Document, Path: Item(c.Path, i), Remove: true})
				}
			}
			return steps
		}
		if len(value) >= len(old.Items) {
			for i := range value {
				var item *Node
				if i < len(old.Items) {
					item = old.Items[i]
				}
				below(Item(c.Path, i), value[i], item)
			}
			return steps
		}
	}
	return []Change{c}
}

// change makes one step in plain values. It is the proof for the same step in the text.
func change(value any, path []Step, c Change) (any, bool) {
	if len(path) == 0 {
		return c.Value, !c.Remove
	}
	step, last := path[0], len(path) == 1
	if !step.List {
		old, isMap := value.(map[string]any)
		if !isMap && value != nil {
			return nil, false
		}
		fields := maps.Clone(old)
		if fields == nil {
			fields = map[string]any{}
		}
		if last && c.Remove {
			_, found := fields[step.Key]
			delete(fields, step.Key)
			return fields, found
		}
		inner, ok := change(fields[step.Key], path[1:], c)
		fields[step.Key] = inner
		return fields, ok
	}
	items, _ := value.([]any)
	at := step.Index
	if step.Match != nil {
		at = slices.IndexFunc(items, func(item any) bool {
			return step.matches(func(field string) (any, bool) { return Lookup(item, field) })
		})
	}
	switch {
	case at < 0 || at > len(items) || at == len(items) && c.Remove:
		return nil, false
	case last && c.Remove:
		return append(append([]any{}, items[:at]...), items[at+1:]...), true
	}
	items = slices.Clone(items)
	if at == len(items) {
		items = append(items, nil)
	}
	inner, ok := change(items[at], path[1:], c)
	items[at] = inner
	return items, ok
}

// apply makes one step in the text.
func apply(data []byte, root *Node, c Change) ([]byte, bool) {
	steps, err := Split(c.Path)
	if err != nil || len(steps) == 0 {
		return nil, false
	}
	t := text{data: data, newline: "\n"}
	if bytes.Contains(data, []byte("\r\n")) {
		t.newline = "\r\n"
	}
	// The way down. parents[i] holds the step i.
	parents, node := []*Node{}, root
	for i, s := range steps {
		if node.style&yaml.FlowStyle != 0 || node.Kind == Scalar {
			// Text inside `[ ]` or `{ }`, and a map or a list that does not exist yet, are written as a whole.
			value, ok := change(node.Value(), steps[i:], c)
			if !ok || i == 0 {
				return nil, false
			}
			return t.replace(parents[i-1], node, value)
		}
		parents = append(parents, node)
		if node = node.step(s); node == nil {
			// The rest of the path does not exist.
			var value any
			if value, _ = change(nil, steps[i+1:], c); c.Remove {
				return nil, false
			}
			if s.List {
				return t.add(parents[i], "", value), s.Match == nil && s.Index == len(parents[i].Items)
			}
			return t.add(parents[i], s.Key, value), parents[i].Kind == Map
		}
	}
	parent := parents[len(parents)-1]
	if !c.Remove {
		return t.replace(parent, node, c.Value)
	}
	if len(parent.Fields)+len(parent.Items) > 1 {
		return t.remove(parent, node)
	}
	// The last entry goes: what stays is an empty map or list, in the place of its parent.
	if len(parents) == 1 {
		return nil, false
	}
	var empty any = map[string]any{}
	if parent.Kind == List {
		empty = []any{}
	}
	return t.replace(parents[len(parents)-2], parent, empty)
}

// text changes a file at the places of its nodes.
type text struct {
	data    []byte
	newline string
}

func (t text) splice(from, to int, insert string) []byte {
	return slices.Concat(t.data[:from], []byte(strings.ReplaceAll(insert, "\n", t.newline)), t.data[to:])
}

// replace writes a value in the place of old, which is a direct child of parent.
func (t text) replace(parent, old *Node, value any) ([]byte, bool) {
	after, column, ok := t.lead(parent, old)
	if !ok {
		return nil, false
	}
	end := t.end(old, column)
	inline, err := inlineText(value, old)
	if err != nil {
		return nil, false
	}
	// The value of a block begins on the next line, so a comment behind its key stays.
	comment := after
	if rest := t.data[after:t.lineEnd(after)]; t.block(old) && old.Kind != Scalar && bytes.HasPrefix(bytes.TrimSpace(rest), []byte("#")) {
		comment += len(rest)
	}
	if inline != "" {
		if t.block(old) {
			return t.splice(after, end, " "+inline+string(t.data[after:comment])), true
		}
		if old.start == after {
			inline = " " + inline
		}
		return t.splice(old.start, end, inline), true
	}
	rendered, ok := render("", value, column)
	if parent.Kind == List {
		rendered, ok = render("-", value, column)
	}
	first, more, _ := strings.Cut(rendered, "\n")
	if !t.block(old) {
		// A comment behind the old value stays on the line of the key, else a literal text would take it in.
		stop := t.lineEnd(end)
		first += string(t.data[end:stop])
		end = stop
	} else if first == "" {
		after = comment
	}
	stop := t.below(end, column)
	return t.splice(after, stop, first+"\n"+more+t.comments(end, stop, column)), ok
}

// block tells whether the text of a node takes lines of its own.
func (t text) block(n *Node) bool {
	return n.style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 || n.Kind != Scalar && n.style&yaml.FlowStyle == 0
}

// lead gives the byte behind the colon or dash of a node, and the indentation of that key or dash.
func (t text) lead(parent, n *Node) (after, column int, ok bool) {
	if parent.Kind == List {
		at := t.dash(parent, n)
		return at + 1, parent.Column - 1, at >= 0
	}
	for _, f := range parent.Fields {
		if f.Value == n {
			at := t.skip(t.end(f.Key, 0), false)
			return at + 1, f.Key.Column - 1, at < len(t.data) && t.data[at] == ':'
		}
	}
	return 0, 0, false
}

// dash gives the byte of the dash of a list entry, or -1.
func (t text) dash(list, item *Node) int {
	at := list.start
	for _, i := range list.Items {
		if at = t.skip(at, true); at >= len(t.data) || t.data[at] != '-' {
			return -1
		}
		if i == item {
			return at
		}
		at = max(at+1, t.end(i, list.Column-1))
	}
	return -1
}

// skip passes spaces, and with lines also line ends and comments.
func (t text) skip(at int, lines bool) int {
	for at < len(t.data) {
		switch b := t.data[at]; {
		case b == ' ', b == '\t', lines && (b == '\n' || b == '\r'):
			at++
		case lines && b == '#':
			at = t.lineEnd(at)
		default:
			return at
		}
	}
	return at
}

func (t text) lineEnd(at int) int {
	if i := bytes.IndexByte(t.data[at:], '\n'); i >= 0 {
		if at += i; at > 0 && t.data[at-1] == '\r' {
			at--
		}
		return at
	}
	return len(t.data)
}

// below gives the end of the line, or of the last comment under it that is deeper than column. A literal text that is
// written there would take such a comment in.
func (t text) below(at, column int) int {
	at = t.lineEnd(at)
	for next := at; next < len(t.data); {
		line := bytes.IndexByte(t.data[next:], '\n') + next + 1
		if line == next {
			break
		}
		next = t.lineEnd(line)
		if comment := bytes.TrimLeft(t.data[line:next], " "); len(comment) > 0 {
			if comment[0] != '#' || next-line-len(comment) <= column {
				break
			}
			at = next
		}
	}
	return at
}

// comments gives the comments between two places, each on a line of its own at the column.
func (t text) comments(from, to, column int) (lines string) {
	for line := range bytes.Lines(t.data[from:to]) {
		if comment := bytes.TrimSpace(line); len(comment) > 0 {
			lines += "\n" + strings.Repeat(" ", column) + string(comment)
		}
	}
	return lines
}

func (t text) lineStart(at int) int { return bytes.LastIndexByte(t.data[:at], '\n') + 1 }

// end gives the byte behind the last character of a node. Lines of a literal text are deeper than indent.
func (t text) end(n *Node, indent int) int {
	at := n.start
	switch {
	case n.Kind != Scalar && n.style&yaml.FlowStyle != 0:
		for _, child := range slices.Concat(fieldValues(n), n.Items) {
			at = t.end(child, indent)
		}
		if at == n.start {
			at++
		}
		for at = t.skip(at, true); at < len(t.data) && t.data[at] == ','; {
			at = t.skip(at+1, true)
		}
		return at + 1
	case n.Kind == Map:
		last := n.Fields[len(n.Fields)-1]
		return max(t.skip(t.end(last.Key, 0), false)+1, t.end(last.Value, last.Key.Column-1))
	case n.Kind == List:
		last := n.Items[len(n.Items)-1]
		return max(t.dash(n, last)+1, t.end(last, n.Column-1))
	case n.style&yaml.DoubleQuotedStyle != 0:
		for at++; at < len(t.data) && t.data[at] != '"'; at++ {
			if t.data[at] == '\\' {
				at++
			}
		}
		return at + 1
	case n.style&yaml.SingleQuotedStyle != 0:
		for at++; at < len(t.data); at++ {
			if t.data[at] == '\'' {
				if at+1 == len(t.data) || t.data[at+1] != '\'' {
					break
				}
				at++
			}
		}
		return at + 1
	case n.style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		end := t.lineEnd(at)
		for next := end; next < len(t.data); {
			line := bytes.IndexByte(t.data[next:], '\n') + next + 1
			if line == next {
				break
			}
			next = t.lineEnd(line)
			if text := bytes.TrimLeft(t.data[line:next], " "); len(text) > 0 {
				if next-line-len(text) <= indent {
					break
				}
				end = next
			}
		}
		return end
	}
	// A plain text can continue on the next lines: its characters stand there in their order, without a comment.
	for _, r := range n.raw {
		if strings.ContainsRune(" \t\n", r) {
			continue
		}
		at = t.skip(at, true)
		at += len(string(r))
	}
	return min(at, len(t.data))
}

func fieldValues(n *Node) []*Node {
	values := make([]*Node, 0, 2*len(n.Fields))
	for _, f := range n.Fields {
		values = append(values, f.Key, f.Value)
	}
	return values
}

// add writes a new key or list entry behind the last one.
func (t text) add(parent *Node, name string, value any) []byte {
	lead, column := "-", parent.Column-1
	var last *Node
	blank := false
	if parent.Kind == Map {
		lead, column = name, parent.Fields[0].Key.Column-1
		key, err := inlineText(name, &Node{})
		if err != nil || key == "" {
			return nil
		}
		lead = key + ":"
		last = parent.Fields[len(parent.Fields)-1].Value
		// In an entry of a list the fields stay together (YAML-4). There the first key is not the first of its line.
		first := parent.Fields[0].Key.start
		blank = t.skip(t.lineStart(first), false) == first && (nonempty(last.Value()) || nonempty(value))
	} else {
		last = parent.Items[len(parent.Items)-1]
		blank = record(last.Value()) || record(value)
	}
	rendered, ok := render(lead, value, column)
	if !ok {
		return nil
	}
	at := t.below(t.end(parent, column), column)
	insert := "\n" + strings.Repeat(" ", column) + lead + rendered
	if blank {
		insert = "\n" + insert
	}
	if at == len(t.data) {
		insert += "\n"
	}
	return t.splice(at, at, insert)
}

func nonempty(value any) bool {
	v := reflect.ValueOf(value)
	return (v.Kind() == reflect.Map || v.Kind() == reflect.Slice) && v.Len() > 0
}

// record tells whether a list entry has several fields or a block below it (YAML-5).
func record(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		return len(v) > 1 || slices.ContainsFunc(slices.Collect(maps.Values(v)), nonempty)
	case []any:
		return len(v) > 1 || slices.ContainsFunc(v, nonempty)
	}
	return false
}

// remove takes a key or a list entry out. One blank line stays between its neighbours.
func (t text) remove(parent, n *Node) ([]byte, bool) {
	after, column, ok := t.lead(parent, n)
	if !ok {
		return nil, false
	}
	begin, next := after-1, -1
	if parent.Kind == List {
		if i := slices.Index(parent.Items, n); i+1 < len(parent.Items) {
			next = t.dash(parent, parent.Items[i+1])
		}
	} else {
		for i, f := range parent.Fields {
			if f.Value == n {
				begin = f.Key.start
				if i+1 < len(parent.Fields) {
					next = parent.Fields[i+1].Key.start
				}
			}
		}
	}
	line := t.lineStart(begin)
	if t.skip(line, false) != begin {
		// It shares its line with the dash of an entry around it. The next one takes its place there.
		return t.splice(begin, max(begin, next), ""), next > 0
	}
	own := t.lineEnd(max(after, t.end(n, column)))
	end := t.below(own, column)
	kept := t.comments(own, end, column)
	isBlank := func(from, to int) bool { return len(bytes.TrimSpace(t.data[from:to])) == 0 }
	for end < len(t.data) {
		end = bytes.IndexByte(t.data[end:], '\n') + end + 1
		if above := t.lineStart(max(0, line-1)); line > 0 && !isBlank(above, line) || !isBlank(end, t.lineEnd(end)) {
			break
		}
	}
	return t.splice(line, end, strings.TrimPrefix(kept+"\n", "\n")), true
}

// inlineText gives a value that fits on one line, or nothing. It keeps the quotes or the brackets of the old one.
func inlineText(value any, old *Node) (string, error) {
	root, err := yamlformat.Node(value)
	if err != nil {
		return "", err
	}
	quotes := old.style & (yaml.SingleQuotedStyle | yaml.DoubleQuotedStyle)
	if s, ok := value.(string); ok && quotes != 0 && !strings.Contains(s, "\n") {
		root.Style = quotes
	} else if len(root.Content) > 0 {
		if old.style&yaml.FlowStyle == 0 || len(old.Fields)+len(old.Items) == 0 {
			return "", nil
		}
		root.Style = yaml.FlowStyle
	}
	out, err := yaml.Marshal(root)
	line := strings.TrimSuffix(string(out), "\n")
	if strings.Contains(line, "\n") {
		return "", err
	}
	return line, err
}

// render gives the text behind a key or a dash in the layout of specs/api/yaml.md, indented for its place.
func render(lead string, value any, column int) (string, bool) {
	var out []byte
	var err error
	if lead == "-" {
		out, err = yamlformat.Marshal([]any{value})
	} else {
		out, err = yamlformat.Marshal(map[string]any{"k": value})
	}
	if err != nil {
		return "", false
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	for i, line := range lines[1:] {
		if line != "" {
			lines[i+1] = strings.Repeat(" ", column) + line
		}
	}
	if lead == "-" {
		return strings.TrimPrefix(strings.Join(lines, "\n"), "-"), true
	}
	return strings.TrimPrefix(strings.Join(lines, "\n"), "k:"), true
}

// plain gives the numbers of Go and of a JSON answer the types that Parse gives them.
func plain(value any) (any, error) {
	switch v := value.(type) {
	case nil, string, bool, int64:
		return v, nil
	case int:
		return int64(v), nil
	case float64:
		if v == math.Trunc(v) && math.Abs(v) < 1<<53 {
			return int64(v), nil
		}
		return v, nil
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i, nil
		}
		return v.Float64()
	case map[string]any:
		fields := make(map[string]any, len(v))
		for name, inner := range v {
			var err error
			if fields[name], err = plain(inner); err != nil {
				return nil, err
			}
		}
		return fields, nil
	case []any:
		items := make([]any, len(v))
		for i, inner := range v {
			var err error
			if items[i], err = plain(inner); err != nil {
				return nil, err
			}
		}
		return items, nil
	}
	return nil, fail.New("internal", "a value of the type %T has no place in a file", value)
}
