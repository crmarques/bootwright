package definition

import (
	"reflect"
	"strings"
	"testing"
)

func problems(all []Problem) string {
	var lines []string
	for _, p := range all {
		lines = append(lines, p.Path+": "+p.Message)
	}
	return strings.Join(lines, "\n")
}

// Proves: DEFINITIONS-5, DEFINITIONS-27, DEFINITIONS-32, DEFINITIONS-36, DEFINITIONS-37, OBJECTS-31, OBJECTS-38, INPUT-7
func TestCheck(t *testing.T) {
	set := load(t)
	shelf := set.Kinds["Shelf"].SchemaFor(set.Extensions["demo-b"].Implementations["Shelf"])
	bare := set.Kinds["Shelf"].SchemaFor()
	box := set.Kinds["Box"].SchemaFor(set.Extensions["demo-b"].Implementations["Shelf"])
	const good = "extension: demo-b\nconfig: {wood: oak}\n"
	const books = "shelfRef: a\ncontent: {books: 1}\n"
	for _, c := range []struct {
		schema     *Schema
		text, want string
	}{
		{shelf, good + "rows: [{level: 1}, {level: 1, side: left}, {level: 2}]", ""},
		{shelf, good + "paper: {any: [thing, 1.5, null, {a: ''}]}\ntags: {a: b}\nrows: [{level: 1}]", ""},
		{shelf, "managed: false\nextension: demo-b", ""},
		{shelf, good + "rows: [{level: 1}]\nowner: {name: ann}", ""},

		{shelf, good, "spec.rows: with `managed: true` a shelf needs `extension` and `rows`"},
		{shelf, "managed: false\nrows: [{level: 1}]", "spec.rows: others own a shelf with `managed: false`"},
		{shelf, "extension: demo-b\nrows: [{level: 1}]", "spec.config.wood: this field is required"},
		{bare, "extension: demo-b\nrows: [{level: 1}]", ""},
		{bare, good + "rows: [{level: 1}]", "spec.config.wood: the extension has no settings of its own here"},
		{shelf, "extension: demo-b\nrows: [{level: 1}]\nconfig: {wood: password}", "spec.config.wood: this must be one of `oak` or `pine`"},
		{shelf, "extension: demo-b\nrows: [{level: 1}]\nconfig: {wood: okk}", "spec.config.wood: this must be one of `oak` or `pine`. Did you mean `oak`?"},
		{shelf, good + "rows: [{level: 1}]\nraws: hunter2", "spec.raws: there is no such field. Did you mean `rows`?"},
		{shelf, good + "rows: [{level: 1, password: hunter2}]", "spec.rows[0].password: there is no such field. Possible are `level`, `side` and `capacity`"},
		{shelf, good + "rows: []", "spec.rows: at least 1 entry must stand here"},
		{shelf, good + "rows: [{level: 0}, {level: 10}, {level: '3'}, {level: 4.0}, {level: }]",
			"spec.rows[0].level: the number must be at least 1\nspec.rows[1].level: the number must be at most 9\n" +
				"spec.rows[2].level: this must be a whole number\nspec.rows[3].level: this must be a whole number\n" +
				"spec.rows[4].level: this must be a whole number, and has no value"},
		{shelf, good + "rows: [{level: 1, side: left}, {level: 2}, {level: 1, side: left}]", "spec.rows[2]: the entries 1 and 3 of the list have the same `level` and `side`"},
		{shelf, good + "rows: [{level: 1}]\nowner: {name: Ann Smith}", "spec.owner.name: the text does not have the right form (`^[a-z]+$`). A short name in lower case."},
		{shelf, good + "rows: [{level: 1}]\ntags: {a: 4.20, b: yes, c: true, d: [x]}",
			"spec.tags.a: this must be a text: put it in quotes\nspec.tags.c: this must be a text: put it in quotes\nspec.tags.d: this must be a text"},

		{box, books + "lockRef: x", "spec.keyholders: this field is required"},
		{box, books + "besideRefs: [a, b, a]", "spec.besideRefs[2]: the same entry stands there twice"},
		{box, books + "keyholders: [{name: a}, {name: b}, {name: c}]", "spec.keyholders: at most 2 entries can stand here"},
		{box, "lockRef: x\ncontent: {}", "spec.content: one of these is required: `books`; `tools` and `drawer`\nspec.shelfRef: this field is required"},
		{box, "shelfRef: a\ncontent: {books: 1, tools: true, drawer: a}", "spec.content: only one of these can stand here: `books`; `tools` and `drawer`"},
		{box, books + "things: [{sort: lamp, watts: 5}, {sort: novel, ownerRef: a}]", ""},
		{box, books + "things: [{sort: novel}, {sort: lamb}, {}, 5]",
			"spec.things[0].ownerRef: this field is required\n" +
				"spec.things[1].sort: this must be one of `lamp`, `novel` or `manual`. Did you mean `lamp`?\n" +
				"spec.things[2].sort: this must be one of `lamp`, `novel` or `manual`\n" +
				"spec.things[3]: this fits none of the allowed forms: A lamp; A book"},
	} {
		if got := problems(c.schema.Check("spec", value(t, c.text))); got != c.want {
			t.Errorf("%s\ngot:\n%s\nwant:\n%s", c.text, got, c.want)
		}
	}
}

// Proves: ENVIRONMENT-5, ENVIRONMENT-6, ENVIRONMENT-7, ENVIRONMENT-22, ENVIRONMENT-23, OBJECTS-2
func TestFill(t *testing.T) {
	set := load(t)
	shelf := set.Kinds["Shelf"].SchemaFor(set.Extensions["demo-a"].Implementations["Shelf"])
	defaults := "siteRef: north\nowner: {name: ann}\ntags: {a: b}\nrows: [{level: 4}]"
	for _, c := range []struct {
		text, want string
		from       map[string]Source
	}{
		{"extension: demo-a", "extension: demo-a\nmanaged: true\nsiteRef: north\nowner: {name: ann, shift: day}\ntags: {a: b}\nrows: [{level: 4, capacity: 10}]",
			map[string]Source{"spec.managed": FromDefinition, "spec.siteRef": FromDefaults, "spec.owner": FromDefaults, "spec.owner.shift": FromDefinition,
				"spec.tags": FromDefaults, "spec.rows": FromDefaults, "spec.rows[0].capacity": FromDefinition}},
		{"managed: false", "managed: false\nsiteRef: north\ntags: {a: b}", map[string]Source{"spec.siteRef": FromDefaults, "spec.tags": FromDefaults}},
		{"managed:\nsiteRef: null\nowner: {shift: night}\ntags: {}\nrows: [{level: 1, side: ''}]\nconfig: {finish: {}}",
			"managed: true\nowner: {name: ann, shift: night}\ntags: {}\nrows: [{level: 1, capacity: 10}]\nconfig: {finish: {color: white}}",
			map[string]Source{"spec.managed": FromDefinition, "spec.owner.name": FromDefaults, "spec.rows[0].capacity": FromDefinition, "spec.config.finish.color": FromDefinition}},
		{"managed: false\npaper: {a: null, b: ''}\ntags: {x: ''}\nsiteRef: south", "managed: false\npaper: {a: null, b: ''}\ntags: {x: ''}\nsiteRef: south", map[string]Source{}},
	} {
		given := value(t, c.text)
		got, from := shelf.Fill("spec", given, value(t, defaults))
		if !reflect.DeepEqual(got, value(t, c.want)) || !reflect.DeepEqual(from, c.from) {
			t.Errorf("%s\ngot  %v\nfrom %v", c.text, got, from)
		}
		if !reflect.DeepEqual(given, value(t, c.text)) {
			t.Errorf("%s: the declared values changed", c.text)
		}
	}
}

// Proves: ENVIRONMENT-11, ENVIRONMENT-21
func TestCheckDefaults(t *testing.T) {
	shelf := load(t).Kinds["Shelf"].Schema
	for text, want := range map[string]string{
		"siteRef: north\nowner: {shift: night}\nrows: [{level: 1}]\ntags: {a: b}\npaper: {a: 1}": "",
		"extension: demo-a":      "spec.extension: this field has no default here: each object declares it itself",
		"config: {wood: oak}":    "spec.config: this field has no default here: each object declares it itself",
		"site: north":            "spec.site: there is no such field. Possible are `managed`, `extension`, `siteRef`, `rows`, `owner`, `tags`, `paper` and `config`",
		"owner: {nam: ann}":      "spec.owner.nam: there is no such field. Did you mean `name`?",
		"rows: [{side: left}]":   "spec.rows[0].level: this field is required",
		"siteRef: 5\ntags: text": "spec.siteRef: this must be a text: put it in quotes\nspec.tags: this must be a map",
	} {
		if got := problems(shelf.CheckDefaults("spec", value(t, text))); got != want {
			t.Errorf("%s\ngot  %s\nwant %s", text, got, want)
		}
	}
}

// Proves: DEFINITIONS-30, DEFINITIONS-31
func TestWalk(t *testing.T) {
	set := load(t)
	got := map[string]string{}
	object := value(t, "shelfRef: a\nbesideRefs: [b, c]\nrequires: [x]\nthings: [{sort: lamp}, {sort: manual, ownerRef: d}]\ncontent: {books: 1}")
	set.Kinds["Box"].SchemaFor().Walk("spec", object, func(at Spot) {
		if at.Schema.Ref != "" {
			got[at.Path] = at.Place + " " + at.Schema.Ref + " " + at.Above
		}
		if at.Schema.CapabilityOn != "" && at.Beside["shelfRef"] != "a" {
			t.Error("the reference is not beside the capabilities")
		}
	})
	want := map[string]string{
		"spec.shelfRef": "spec.shelfRef Shelf spec", "spec.besideRefs[0]": "spec.besideRefs[] Box spec", "spec.besideRefs[1]": "spec.besideRefs[] Box spec",
		"spec.things[1].ownerRef": "spec.things[].ownerRef Box spec.things[1]",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

// Proves: OBJECTS-31, OBJECTS-32, BUILD-6
func TestDifferences(t *testing.T) {
	set := load(t)
	shelf := set.Kinds["Shelf"].SchemaFor(set.Extensions["demo-a"].Implementations["Shelf"])
	form := func(text string) any { return shelf.Canonical(value(t, text)) }
	old := form("rows: [{level: 1, capacity: 5}, {level: 2, side: left}]\npaper: {list: [1, 2]}\ntags: {a.b: x}\nconfig: {wood: oak}")
	same := form("config: {wood: oak}\npaper: {list: [1, 2]}\nrows: [{side: left, level: 2}, {level: 1, capacity: 5}]\ntags: {a.b: x}")
	if Digest(old) != Digest(same) || Differences("spec", old, same) != nil {
		t.Error("the order of entries with a key has a meaning")
	}
	new := form("rows: [{level: 1, capacity: 6}, {level: 3}]\npaper: {list: [2, 1]}\ntags: {a.b: y}")
	if Digest(old) == Digest(new) {
		t.Error("two values have one digest")
	}
	got := Differences("spec", old, new)
	want := []Difference{
		{"spec.config", map[string]any{"wood": "oak"}, nil},
		{"spec.paper.list", []any{int64(1), int64(2)}, []any{int64(2), int64(1)}},
		{"spec.rows[level=1].capacity", int64(5), int64(6)},
		{"spec.rows[level=2,side=left]", map[string]any{"level": int64(2), "side": "left"}, nil},
		{"spec.rows[level=3]", nil, map[string]any{"level": int64(3)}},
		{`spec.tags["a.b"]`, "x", "y"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	record, err := Decode([]byte(`{"a": [1, 2.5, "x", null, true, {"b": 9007199254740993}]}`))
	if err != nil || !reflect.DeepEqual(record, map[string]any{"a": []any{int64(1), 2.5, "x", nil, true, map[string]any{"b": int64(9007199254740993)}}}) {
		t.Errorf("got %v, %v", record, err)
	}
}
