package operationstore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// pinnedRecords are the persisted records whose every member a golden must
// pin, each with the goldens that show it.
var pinnedRecords = []struct {
	name    string
	shape   reflect.Type
	goldens []string
}{
	{"operation", reflect.TypeFor[operationRegistration](), []string{"operation-*.golden"}},
	{"operation-status", reflect.TypeFor[operationStatus](), []string{"status-*.golden"}},
	{"attempt", reflect.TypeFor[Attempt](), []string{"attempt-*.golden", "resolution-*.golden"}},
	{"block", reflect.TypeFor[BlockRecord](), []string{"block-*.golden"}},
	{"index", reflect.TypeFor[Index](), []string{"index*.golden", "compacted-index.golden"}},
	{"journal event", reflect.TypeFor[journalEvent](), []string{"journal-*.golden"}},
	{"journal horizon", reflect.TypeFor[journalHorizon](), []string{"journal-horizon.golden"}},
}

// keyPaths lists the JSON member path of every field a record shape encodes,
// omitempty ones included, named as encoding/json names them; a slice adds [], a map {}, an embedded struct or
// pointer to one is flattened, and raw JSON ends a path.
func keyPaths(shape reflect.Type, prefix string) []string {
	var paths []string
	walkRecordKeys(shape, prefix, func(path string, _ bool) { paths = append(paths, path) })
	return paths
}

func walkRecordKeys(shape reflect.Type, prefix string, visit func(path string, optional bool)) {
	for shape.Kind() == reflect.Pointer {
		shape = shape.Elem()
	}
	if shape == reflect.TypeFor[json.RawMessage]() {
		return
	}
	switch shape.Kind() {
	case reflect.Slice:
		walkRecordKeys(shape.Elem(), prefix+"[]", visit)
	case reflect.Map:
		walkRecordKeys(shape.Elem(), prefix+"{}", visit)
	case reflect.Struct:
		for index := range shape.NumField() {
			field := shape.Field(index)
			tag := field.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, options, _ := strings.Cut(tag, ",")
			embedded := field.Type
			if embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}
			if field.Anonymous && name == "" && embedded.Kind() == reflect.Struct {
				walkRecordKeys(embedded, prefix, visit)
				continue
			}
			if !field.IsExported() {
				continue
			}
			if name == "" {
				name = field.Name
			}
			path := prefix + "." + name
			visit(path, slices.Contains(strings.Split(options, ","), "omitempty") || slices.Contains(strings.Split(options, ","), "omitzero"))
			walkRecordKeys(field.Type, path, visit)
		}
	}
}

// seenPaths lists the member paths a golden's JSON document holds with a
// non-zero value.
func seenPaths(value any, prefix string, seen map[string]bool) {
	switch typed := value.(type) {
	case map[string]any:
		for name, member := range typed {
			path := prefix + "." + name
			if !zeroJSON(member) {
				seen[path] = true
			}
			seenPaths(member, path, seen)
		}
	case []any:
		for _, member := range typed {
			seenPaths(member, prefix+"[]", seen)
		}
	}
}

func zeroJSON(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return typed == ""
	case float64:
		return typed == 0
	case bool:
		return !typed
	case []any:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	}
	return false
}

// reachProblems names each member of the shape's paths no seen path reaches.
func reachProblems(name string, paths []string, seen map[string]bool) []string {
	var problems []string
	for _, path := range paths {
		if !seen[path] && !strings.Contains(path, "{}") {
			problems = append(problems, name+path)
		}
	}
	return problems
}

// TestEveryRecordFieldIsPinnedByAGolden holds each member a persisted record
// encodes to a golden that shows it with a value, so renaming a tag or
// dropping a member of an optional field cannot pass unseen.
func TestEveryRecordFieldIsPinnedByAGolden(t *testing.T) {
	for _, record := range pinnedRecords {
		var names []string
		for _, pattern := range record.goldens {
			matched, err := filepath.Glob(filepath.Join("testdata", pattern))
			if err != nil || len(matched) == 0 {
				t.Fatalf("%s: no golden matches %s (%v)", record.name, pattern, err)
			}
			names = append(names, matched...)
		}
		seen := map[string]bool{}
		for _, name := range names {
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			var document any
			if err := json.Unmarshal(data, &document); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			seenPaths(document, "", seen)
		}
		for _, problem := range reachProblems(record.name, keyPaths(record.shape, ""), seen) {
			t.Errorf("%s is pinned by no golden: add a record that shows it to the goldens", problem)
		}
	}
}

func TestAFieldNoGoldenShowsIsReported(t *testing.T) {
	paths := keyPaths(reflect.TypeFor[struct {
		Kept    string   `json:"kept"`
		Dropped []string `json:"dropped,omitempty"`
		Inner   *struct {
			Code string `json:"code"`
		} `json:"inner,omitempty"`
		Raw json.RawMessage `json:"raw"`
	}](), "")
	want := []string{".kept", ".dropped", ".inner", ".inner.code", ".raw"}
	if !slices.Equal(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
	seen := map[string]bool{}
	var document any
	if err := json.Unmarshal([]byte(`{"kept":"x","dropped":[],"inner":{"code":""},"raw":null}`), &document); err != nil {
		t.Fatal(err)
	}
	seenPaths(document, "", seen)
	got := reachProblems("r", paths, seen)
	sort.Strings(got)
	if !slices.Equal(got, []string{"r.dropped", "r.inner.code", "r.raw"}) {
		t.Fatalf("problems = %v", got)
	}
}

type keyPathsEmbedded struct {
	Code string `json:"code"`
}

// keyPathsMatchEncoding holds keyPaths of a shape to the members
// encoding/json writes for a value of it.
func keyPathsMatchEncoding(t *testing.T, value any, want []string) {
	t.Helper()
	paths := keyPaths(reflect.TypeOf(value), "")
	if !slices.Equal(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	encoded := []string{}
	for name := range document {
		encoded = append(encoded, "."+name)
	}
	sort.Strings(encoded)
	sorted := slices.Sorted(slices.Values(paths))
	if !slices.Equal(sorted, encoded) {
		t.Fatalf("paths = %v, encoding/json writes %v", sorted, encoded)
	}
}

func TestKeyPathsNamesAnUntaggedFieldByItsGoName(t *testing.T) {
	keyPathsMatchEncoding(t, struct {
		Tagged   string `json:"tagged"`
		Untagged string
		Options  string `json:",omitempty"`
		Skipped  string `json:"-"`
		_        int
	}{Options: "x"}, []string{".tagged", ".Untagged", ".Options"})
}

func TestKeyPathsFlattensAnEmbeddedPointer(t *testing.T) {
	keyPathsMatchEncoding(t, struct {
		*keyPathsEmbedded
		Own string `json:"own"`
	}{keyPathsEmbedded: &keyPathsEmbedded{}}, []string{".code", ".own"})
}
