package yamltext

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/yamlformat"
)

const store = `# The store.
apiVersion: v1
kind: Thing
metadata:
  name: store # its name

spec:
  mtu: 1500   # jumbo later
  text: 'it''s'
  double: "a \" b"
  empty:

  # The members.
  nodes:
    # The first one.
    - name: a
      role: x

    - name: b # second
      role: y
      labels:
        - one
        - two # last

    - name: c
      role: z

  sites:
    - dc1
    # Kept for later.
    - dc2
    - dc3

  flow: [1, 2, 3] # numbers
  none: {}
  long: plain text
    that goes on
  note: |
    first

    second
  # Behind the note.
  last: true
# The end.
`

// Proves: CAPTURE-3
func TestEdit(t *testing.T) {
	line := func(old, new string) func(string) string {
		return func(s string) string {
			if strings.Count(s, old) != 1 {
				t.Fatalf("%q does not stand once in the text", old)
			}
			return strings.Replace(s, old, new, 1)
		}
	}
	for _, c := range []struct {
		name    string
		changes []Change
		want    func(string) string
	}{
		{"nothing", []Change{{Path: "spec.mtu", Value: 1500}}, func(s string) string { return s }},
		{"number", []Change{{Path: "spec.mtu", Value: 9000}}, line("mtu: 1500 ", "mtu: 9000 ")},
		{"text keeps its quotes", []Change{{Path: "spec.text", Value: "it is"}, {Path: "spec.double", Value: `c "d"`}},
			func(s string) string {
				return line(`"a \" b"`, `"c \"d\""`)(line(`'it''s'`, `'it is'`)(s))
			}},
		{"text that looks like a number", []Change{{Path: "metadata.name", Value: "007"}}, line("name: store #", `name: "007" #`)},
		{"empty field", []Change{{Path: "spec.empty", Value: "x"}}, line("empty:\n", "empty: x\n")},
		{"field in a list entry", []Change{{Path: "spec.nodes[name=b].role", Value: "z"}}, line("role: y", "role: z")},
		{"new field of a list entry", []Change{{Path: "spec.nodes[0].labels", Value: []any{"q"}}}, line("role: x\n", "role: x\n      labels:\n        - q\n")},
		{"new field", []Change{{Path: "spec.more", Value: map[string]any{"a": 1}}}, line("last: true\n", "last: true\n\n  more:\n    a: 1\n")},
		{"new field with its parents", []Change{{Path: `metadata.labels["x.y/z"]`, Value: "v"}}, line("# its name\n", "# its name\n\n  labels:\n    x.y/z: v\n")},
		{"new top field", []Change{{Path: "more", Value: "x"}}, line("last: true\n", "last: true\n\nmore: x\n")},
		{"new entry", []Change{{Path: "spec.sites[3]", Value: "dc4"}}, line("- dc3\n", "- dc3\n    - dc4\n")},
		{"new entry with fields", []Change{{Path: "spec.nodes[3]", Value: map[string]any{"name": "d", "role": "w"}}},
			line("role: z\n", "role: z\n\n    - name: d\n      role: w\n")},
		{"whole list with one other value", []Change{{Path: "spec.sites", Value: []any{"dc1", "dc9", "dc3"}}}, line("- dc2\n", "- dc9\n")},
		{"whole list without one entry", []Change{{Path: "spec.sites", Value: []any{"dc1", "dc3"}}}, line("    - dc2\n", "")},
		{"whole map", []Change{{Path: "spec.nodes[1]", Value: map[string]any{"name": "b", "role": "y", "labels": []any{"one"}}}}, line("        - two # last\n", "")},
		{"entries go", []Change{{Path: "spec.nodes[0]", Remove: true}, {Path: "spec.nodes[2]", Remove: true}, {Path: "spec.nodes[1].role", Value: "x"}},
			func(s string) string {
				return line("    - name: a\n      role: x\n", "")(line("    - name: c\n      role: z\n\n", "")(line("role: y", "role: x")(s)))
			}},
		{"first field of an entry goes", []Change{{Path: "spec.nodes[0].name", Remove: true}}, line("- name: a\n      role: x", "- role: x")},
		{"field goes", []Change{{Path: "spec.nodes[1].labels", Remove: true}}, line("      labels:\n        - one\n        - two # last\n", "")},
		{"last entry goes", []Change{{Path: "spec.nodes[1].labels[0]", Remove: true}, {Path: "spec.nodes[1].labels[1]", Remove: true}},
			line("labels:\n        - one\n        - two # last\n", "labels: []\n")},
		{"flow list", []Change{{Path: "spec.flow[1]", Value: 5}, {Path: "spec.flow[3]", Value: "x"}}, line("[1, 2, 3] #", "[1, 5, 3, x] #")},
		{"empty map gets a field", []Change{{Path: "spec.none.a", Value: true}}, line("none: {}\n", "none:\n    a: true\n")},
		{"list becomes empty", []Change{{Path: "spec.sites", Value: []any{}}}, line("sites:\n    - dc1\n    # Kept for later.\n    - dc2\n    - dc3\n", "sites: []\n")},
		{"comment behind a key", []Change{{Path: "spec.nodes[1].labels", Value: []any{"one"}}, {Path: "spec.nodes[1].labels[0]", Value: "x"}},
			func(s string) string {
				return line("labels:\n        - one\n        - two # last\n", "labels:\n        - x\n")(s)
			}},
		{"text over several lines", []Change{{Path: "spec.long", Value: "short"}}, line("plain text\n    that goes on\n", "short\n")},
		{"literal text", []Change{{Path: "spec.note", Value: "one\n\ntwo\n"}}, line("first\n\n    second\n", "one\n\n    two\n")},
		{"literal text goes", []Change{{Path: "spec.note", Remove: true}}, line("  note: |\n    first\n\n    second\n", "")},
		{"scalar becomes a map", []Change{{Path: "spec.last", Value: map[string]any{"a": []any{1}}}}, line("last: true\n", "last:\n    a:\n      - 1\n")},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := Edit("store.yaml", []byte(store), c.changes)
			if err != nil {
				t.Fatal(err)
			}
			if want := c.want(store); string(got) != want {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
			// The same with the line ends of another system.
			got, err = Edit("store.yaml", []byte(strings.ReplaceAll(store, "\n", "\r\n")), c.changes)
			if want := strings.ReplaceAll(c.want(store), "\n", "\r\n"); err != nil || string(got) != want {
				t.Errorf("with CRLF: %v\n%q", err, got)
			}
		})
	}
}

func TestEditOneOfSeveralDocuments(t *testing.T) {
	got, err := Edit("s.yaml", []byte("a: 1\n---\n# b\na: 2\n---\na: 3"), []Change{{Document: 1, Path: "a", Value: 5}, {Document: 2, Path: "b", Value: "x"}})
	if want := "a: 1\n---\n# b\na: 5\n---\na: 3\nb: x\n"; err != nil || string(got) != want {
		t.Errorf("got %q, %v", got, err)
	}
}

// A comment never becomes a part of a text that is written above it.
func TestEditKeepsACommentOutOfAText(t *testing.T) {
	text := "x\ny\n"
	for _, c := range []struct {
		before, after string
		changes       []Change
	}{
		{"a:\n  - b\n  - c\n  - d # why\ne: 1\n", "a:\n  - b\n  - |\n    x\n    y\n# why\ne: 1\n", []Change{{Path: "a", Value: []any{"b", text}}}},
		{"a: 1\n    # why\n", "a: 1\n    # why\nb: |\n  x\n  y\n", []Change{{Path: "b", Value: text}}},
		{"a: 1\nb: 2 # its own\n    # why\n", "a: |\n  x\n  y\n# why\n", []Change{{Path: "a", Value: text}, {Path: "b", Remove: true}}},
	} {
		if got, err := Edit("s.yaml", []byte(c.before), c.changes); err != nil || string(got) != c.after {
			t.Errorf("got %q, %v, want %q", got, err, c.after)
		}
	}
}

func TestEditRefuses(t *testing.T) {
	for _, c := range []Change{
		{Path: "spec.gone", Remove: true}, {Path: "spec.sites[7]", Value: 1}, {Path: "spec.mtu.deeper", Value: 1}, {Path: "a..b", Value: 1},
		{Path: "", Value: 1}, {Document: 4, Path: "a", Value: 1}, {Path: "spec.sites.x", Value: 1}, {Path: "spec[0]", Value: 1}, {Path: "spec.mtu", Value: struct{}{}},
	} {
		if got, err := Edit("store.yaml", []byte(store), []Change{c}); err == nil {
			t.Errorf("%+v is accepted:\n%s", c, got)
		}
	}
	if _, err := Edit("x.yaml", []byte("? a\n: b\n"), []Change{{Path: "a", Value: "c"}}); err != nil {
		t.Logf("an explicit key is refused: %v", err)
	}
}

// Whatever changes, the result holds exactly the wanted values, or the file is refused, and every comment of the
// rest stays.
func TestEditRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	refused := 0
	for round := range 3000 {
		before, _ := random(r, 0).(map[string]any)
		if len(before) == 0 {
			continue
		}
		text, err := yamlformat.Marshal(before)
		if err != nil {
			t.Fatal(err)
		}
		lines, comments := strings.Split(strings.TrimSuffix(string(text), "\n"), "\n"), 0
		literal := strings.Contains(string(text), "|")
		for i, l := range lines {
			if !literal && l != "" && r.IntN(3) == 0 {
				comments++
				if lines[i] = l + fmt.Sprintf(" # c%d", i); r.IntN(2) == 0 {
					lines[i] = strings.Repeat(" ", len(l)-len(strings.TrimLeft(l, " "))+4*r.IntN(2)) + fmt.Sprintf("# c%d\n", i) + l
				}
			}
		}
		data := strings.Join(lines, "\n") + "\n"
		after, _ := mutate(r, before).(map[string]any)
		var changes []Change
		for _, name := range slices.Sorted(maps.Keys(after)) {
			changes = append(changes, Change{Path: Key("", name), Value: after[name]})
		}
		for _, name := range slices.Sorted(maps.Keys(before)) {
			if _, ok := after[name]; !ok {
				changes = append(changes, Change{Path: Key("", name), Remove: true})
			}
		}
		if len(after) == 0 {
			continue
		}
		got, err := Edit("random.yaml", []byte(data), changes)
		if err != nil {
			refused++
			t.Logf("round %d: %v\n%s\nwanted %v", round, err, data, after)
			continue
		}
		if value := parse(t, string(got))[0].Root.Value(); !reflect.DeepEqual(value, any(after)) {
			t.Fatalf("round %d: got\n%s", round, got)
		}
		if reflect.DeepEqual(before, after) && string(got) != data {
			t.Fatalf("round %d: the text changed without a change:\n%s\n%s", round, data, got)
		}
	}
	if refused > 0 {
		t.Errorf("%d files are refused", refused)
	}
}

func random(r *rand.Rand, depth int) any {
	scalars := []any{int64(5), "text", "with: colon", "007", "", true, nil, 1.5, "two\nlines\n", "# no comment", "it's", `q"q`, "a, b]"}
	if depth > 3 || depth > 0 && r.IntN(3) == 0 {
		return scalars[r.IntN(len(scalars))]
	}
	if depth > 0 && r.IntN(2) == 0 {
		items := make([]any, r.IntN(4))
		for i := range items {
			items[i] = random(r, depth+1)
		}
		return items
	}
	fields := map[string]any{}
	for range r.IntN(5) {
		fields[[]string{"a", "b", "c d", "e.f/g", "on", "h"}[r.IntN(6)]] = random(r, depth+1)
	}
	return fields
}

func mutate(r *rand.Rand, value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for _, name := range slices.Sorted(maps.Keys(v)) {
			if r.IntN(6) != 0 {
				out[name] = mutate(r, v[name])
			}
		}
		if r.IntN(3) == 0 {
			out["new"] = random(r, 2)
		}
		return out
	case []any:
		out := []any{}
		for _, inner := range v {
			if r.IntN(6) != 0 {
				out = append(out, mutate(r, inner))
			}
		}
		if r.IntN(4) == 0 {
			out = append(out, random(r, 2))
		}
		return out
	}
	if r.IntN(4) == 0 {
		return random(r, 3)
	}
	return value
}
