package yamltext

import (
	"reflect"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/fail"
)

func parse(t *testing.T, data string) []*Document {
	t.Helper()
	docs, err := Parse("input.yaml", []byte(data))
	if err != nil {
		t.Fatalf("Parse(%q): %v", data, err)
	}
	return docs
}

// Proves: OBJECTS-2
func TestParseConvertsNoValue(t *testing.T) {
	docs := parse(t, "a: 1\nb: \"3\"\nc: yes\nd: true\ne: ~\nf:\ng: 1.5\nh: 2026-01-01\ni: 52:54:00:12:34:56\nj: |\n  x\n  y\nk: >-\n  a\n  b\nl: [1, x]\nm: {}\n---\nn: -7\n---\n")
	want := map[string]any{
		"a": int64(1), "b": "3", "c": "yes", "d": true, "e": nil, "f": nil, "g": 1.5, "h": "2026-01-01", "i": "52:54:00:12:34:56",
		"j": "x\ny\n", "k": "a b", "l": []any{int64(1), "x"}, "m": map[string]any{},
	}
	if got := docs[0].Root.Value(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v\nwant %#v", got, want)
	}
	if len(docs) != 3 || !reflect.DeepEqual(docs[1].Root.Value(), map[string]any{"n": int64(-7)}) || docs[2].Root.Value() != nil {
		t.Errorf("the documents are not apart: %d", len(docs))
	}
}

func TestParseKeepsPlaces(t *testing.T) {
	root := parse(t, "é: ü\nspec:\n  nodes:\n    - name: a\n      role: x\n    - name: b\n      \"o.k\": é y\n  flow: [é, {x: 1}]\n")[0].Root
	for path, want := range map[string][2]int{
		"é": {1, 1}, "spec": {2, 1}, "spec.nodes": {3, 3}, "spec.nodes[0]": {4, 7}, "spec.nodes[0].role": {5, 7}, `spec.nodes[1]["o.k"]`: {7, 7},
		"spec.nodes[name=b]": {6, 7}, "spec.flow[1].x": {8, 14}, "spec.nodes[1].gone.deeper": {6, 7}, "spec.gone": {2, 1}, "gone": {1, 1},
	} {
		if path == "é" {
			path = Key("", "é")
		}
		if line, column := root.Place(path); line != want[0] || column != want[1] {
			t.Errorf("%s is at %d:%d, want %d:%d", path, line, column, want[0], want[1])
		}
	}
	if n := root.Find("spec.nodes[1].name"); n == nil || n.Scalar != "b" || n.Line != 6 || n.Column != 13 {
		t.Errorf("wrong node: %+v", n)
	}
	if root.Find("spec.nodes[2]") != nil || root.Find("spec.nodes.name") != nil || root.Find("spec..") != nil {
		t.Error("a path that leads nowhere finds something")
	}
}

// Proves: OBJECTS-2, OBJECTS-3, INPUT-5, INPUT-7
func TestParseRefuses(t *testing.T) {
	const secret = "hunter2"
	for _, c := range []struct {
		name, data, message string
		line                int
	}{
		{"duplicate key", "a: 1\nb: 2\na: " + secret + "\n", "the key `a` stands twice, first on line 1", 3},
		{"anchor", "a: 1\nb: &x " + secret + "\n", "anchors and aliases", 2},
		{"alias", "a: &x 1\nb: *x\n", "anchors and aliases", 1},
		{"unknown alias", "a: *" + secret + "\n", "anchors and aliases", 0},
		{"merge key", "a: 1\n<<: {b: 1}\n", "merge key", 2},
		{"tag", "a: !!str 1\n", "a YAML tag", 1},
		{"own tag", "a: !vault " + secret + "\n", "a YAML tag", 1},
		{"lone tag", "é: ü\na: ! true\n", "a YAML tag", 2},
		{"tag on a map", "a: !!map\n  b: 1\n", "a YAML tag", 1},
		{"key that is a number", "80: a\n", "a key must be a text", 1},
		{"key that is a list", "? [a]\n: b\n", "a key must be a text", 1},
		{"leading zero", "mode: 0755\n", "put it in quotes", 1},
		{"underscore", "a: 1_000\n", "put it in quotes", 1},
		{"hexadecimal", "a: 0x1f\n", "put it in quotes", 1},
		{"infinite", "a: .inf\n", "put it in quotes", 1},
		{"large number", "a: 18446744073709551616\n", "too large", 1},
		{"tab", "a:\n\tb: 1\n", "no valid YAML", 2},
		{"colon", "a: " + secret + ": c\n", "no valid YAML", 1},
		{"open list", "a: 1\nb: 2\n- c\n", "no valid YAML", 3},
		{"directive", "%YAML 1.2\n---\na: 1\n", "%YAML directive", 1},
		{"control character", "a: 1\nb: \"x\x01\"\n", "control character (U+0001)", 2},
		{"line separator", "a: \"x\u2028\"\n", "control character (U+2028)", 1},
		{"old line end", "a: 1\rb: 2\r", "control character (U+000D)", 1},
		{"no UTF-8", "a: 1\nb: \xff\n", "not valid UTF-8", 2},
		{"byte order mark", "\ufeffa: 1\n", "byte order mark", 1},
		{"size", "# " + strings.Repeat("x", MaxBytes), "larger than 1 MiB", 0},
		{"depth", strings.Repeat("[", 70) + strings.Repeat("]", 70), "nested deeper", 1},
		{"number of values", "[" + strings.Repeat("1,", maxNodes) + "]", "more than 100000 values", 1},
		{"number of documents", strings.Repeat("---\na: 1\n", maxDocuments+1), "more than 256 documents", 513},
	} {
		_, err := Parse("input.yaml", []byte(c.data))
		all := fail.All(err)
		if len(all) == 0 {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		if e := all[0]; e.Code != "input.invalid" || e.File != "input.yaml" || e.Line != c.line || !strings.Contains(e.Message, c.message) {
			t.Errorf("%s: got %v", c.name, e)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the message shows a value: %v", c.name, err)
		}
	}
}

func TestParseReportsAllProblemsOfAFile(t *testing.T) {
	_, err := Parse("input.yaml", []byte("a: 1\na: 2\nb: &x 1\nc: 010\n"))
	if got := len(fail.All(err)); got != 3 {
		t.Errorf("got %d problems: %v", got, err)
	}
}

func TestPaths(t *testing.T) {
	for _, path := range []string{"", "spec", "spec.nodes[0].role", `metadata.labels["example.com/site"]`, "a[name=x].b", `a[key="x, y",effect=NoSchedule][3]`, `["a b"].c`} {
		steps, err := Split(path)
		if err != nil || Join("", steps...) != path {
			t.Errorf("%q became %q (%v)", path, Join("", steps...), err)
		}
	}
	for _, path := range []string{".a", "a.", "a..b", "a[", "a[]", "a[-1]", "a[x]", `a["x]`, "a[0]b", "a[x=1", "a b"} {
		if _, err := Split(path); err == nil {
			t.Errorf("%q is accepted", path)
		}
	}
	value := parse(t, "a:\n  - name: x\n    n: 1\n  - name: y\n    n: 2\n")[0].Root.Value()
	if got, ok := Lookup(value, "a[name=y].n"); !ok || got != int64(2) {
		t.Errorf("got %v", got)
	}
	if got, ok := Lookup(value, "a[n=1].name"); !ok || got != "x" {
		t.Errorf("got %v", got)
	}
	for _, path := range []string{"a[name=z]", "a[2]", "a.name", "b", "a["} {
		if _, ok := Lookup(value, path); ok {
			t.Errorf("%q finds something", path)
		}
	}
}
