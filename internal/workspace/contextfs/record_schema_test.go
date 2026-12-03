//go:build linux && amd64

package contextfs

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

var contextRecordSchemas = []struct {
	title    string
	shape    reflect.Type
	version  string
	versions bool
}{
	{"Registry", reflect.TypeFor[registryRecord](), "contexts.RegistryVersion", true},
	{"Context record", reflect.TypeOf(selectedBeforeHistory).In(0), "", false},
	{"Reservation", reflect.TypeFor[reservation](), "contextfs.ReservationVersion", true},
	{"Input manifest", reflect.TypeFor[manifest](), "contextfs.ManifestVersion", true},
	{"Manifest file", reflect.TypeFor[frozenFile](), "", false},
	{"User selection", reflect.TypeFor[contexts.Selection](), "contexts.SelectionVersion", true},
	{"Selection receipt", reflect.TypeFor[selectionReceipt](), "contextfs.SelectionReceiptVersion", true},
}

// memberPaths lists the JSON path of every member a record shape encodes,
// omitempty ones included; a struct field adds its own members, and any other
// field, a slice or a pointer included, is one member.
func memberPaths(shape reflect.Type, prefix string) []string {
	var paths []string
	for index := range shape.NumField() {
		field := shape.Field(index)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		if field.Type.Kind() == reflect.Struct {
			paths = append(paths, memberPaths(field.Type, prefix+name+".")...)
			continue
		}
		paths = append(paths, prefix+name)
	}
	return paths
}

// schemaMembers reads the member column of each table of the Record schemas
// section of the contexts spec, by the heading of its record.
func schemaMembers(t *testing.T) (map[string][]string, map[string]string) {
	t.Helper()
	data, err := os.ReadFile("../../../specs/contexts.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(data), "\n## Record schemas\n")
	if !found {
		t.Fatal("specs/contexts.md has no Record schemas section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	members, versions := map[string][]string{}, map[string]string{}
	title := ""
	for _, line := range strings.Split(section, "\n") {
		if heading, ok := strings.CutPrefix(line, "#### "); ok {
			title = heading
			continue
		}
		cells := strings.Split(line, "|")
		if title == "" || len(cells) < 4 || !strings.HasPrefix(cells[1], " `") {
			continue
		}
		member := strings.Trim(strings.TrimSpace(cells[1]), "`")
		members[title] = append(members[title], member)
		if member == "version" {
			versions[title] = cells[3]
		}
	}
	return members, versions
}

func schemaProblems(title string, shape reflect.Type, rows []string) []string {
	var problems []string
	code := memberPaths(shape, "")
	for _, member := range code {
		if !slices.Contains(rows, member) {
			problems = append(problems, title+": member "+member+" has no row")
		}
	}
	for _, row := range rows {
		if !slices.Contains(code, row) {
			problems = append(problems, title+": row "+row+" names no member")
		}
	}
	if !slices.Equal(code, rows) && len(problems) == 0 {
		problems = append(problems, title+": rows are not in the canonical order of the members")
	}
	return problems
}

func TestEveryContextRecordMemberHasASchemaRow(t *testing.T) {
	members, versions := schemaMembers(t)
	for _, record := range contextRecordSchemas {
		for _, problem := range schemaProblems(record.title, record.shape, members[record.title]) {
			t.Errorf("%s", problem)
		}
		if record.versions && !strings.Contains(versions[record.title], "`"+record.version+"`") {
			t.Errorf("%s: its version row does not name %s", record.title, record.version)
		}
	}
}

func TestTheSchemaReflectionNamesAMemberNoRowShowsAndARowNoMemberHas(t *testing.T) {
	type shape struct {
		Kept    string `json:"kept"`
		Dropped []int  `json:"dropped,omitempty"`
		Inner   struct {
			Code string `json:"code"`
		} `json:"inner"`
		Skipped string `json:"-"`
	}
	if got := memberPaths(reflect.TypeFor[shape](), ""); !slices.Equal(got, []string{"kept", "dropped", "inner.code"}) {
		t.Fatalf("members = %v", got)
	}
	got := schemaProblems("planted", reflect.TypeFor[shape](), []string{"kept", "inner.code", "extra"})
	want := []string{"planted: member dropped has no row", "planted: row extra names no member"}
	if !slices.Equal(got, want) {
		t.Fatalf("problems = %v, want %v", got, want)
	}
	got = schemaProblems("planted", reflect.TypeFor[shape](), []string{"dropped", "kept", "inner.code"})
	if len(got) != 1 || !strings.Contains(got[0], "canonical order") {
		t.Fatalf("problems = %v", got)
	}
}
