//go:build linux && amd64

package contextfs

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/managedos"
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
	{"Media record", reflect.TypeFor[struct {
		Version int `json:"version"`
		managedos.MediaEntry
	}](), "managedos.MediaRecordVersion", true},
}

// schemaMember is one JSON member a record shape encodes. It is optional when
// it or a struct that holds it is omitted when empty.
type schemaMember struct {
	path     string
	optional bool
}

// memberPaths lists every member a record shape encodes; a struct field adds
// its own members, an embedded one adds them to its holder's, and any other
// field, a slice or a pointer included, is one member.
func memberPaths(shape reflect.Type, prefix string, optional bool) []schemaMember {
	var members []schemaMember
	for index := range shape.NumField() {
		field := shape.Field(index)
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		omitted := optional || strings.Contains(options, "omitempty") || strings.Contains(options, "omitzero")
		switch {
		case name == "" && field.Anonymous && field.Type.Kind() == reflect.Struct:
			members = append(members, memberPaths(field.Type, prefix, omitted)...)
		case name == "":
		case field.Type.Kind() == reflect.Struct:
			members = append(members, memberPaths(field.Type, prefix+name+".", omitted)...)
		default:
			members = append(members, schemaMember{prefix + name, omitted})
		}
	}
	return members
}

// schemaRow is one row of a record's table: its member and its Presence cell.
type schemaRow struct{ member, presence string }

// schemaMembers reads the rows of each table of the Record schemas section of
// the contexts spec, by the heading of its record.
func schemaMembers(t *testing.T) (map[string][]schemaRow, map[string]string) {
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
	rows, versions := map[string][]schemaRow{}, map[string]string{}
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
		rows[title] = append(rows[title], schemaRow{member, strings.TrimSpace(cells[2])})
		if member == "version" {
			versions[title] = cells[3]
		}
	}
	return rows, versions
}

func schemaProblems(title string, shape reflect.Type, rows []schemaRow) []string {
	var problems []string
	code := memberPaths(shape, "", false)
	rowFor := func(path string) (schemaRow, bool) {
		at := slices.IndexFunc(rows, func(row schemaRow) bool { return row.member == path })
		if at < 0 {
			return schemaRow{}, false
		}
		return rows[at], true
	}
	for _, member := range code {
		row, found := rowFor(member.path)
		switch {
		case !found:
			problems = append(problems, title+": member "+member.path+" has no row")
		case (row.presence == "optional") != member.optional || row.presence != "optional" && row.presence != "required":
			problems = append(problems, title+": member "+member.path+" is "+row.presence+" in its row, which contradicts its tag")
		}
	}
	for _, row := range rows {
		if !slices.ContainsFunc(code, func(member schemaMember) bool { return member.path == row.member }) {
			problems = append(problems, title+": row "+row.member+" names no member")
		}
	}
	if len(problems) == 0 && !slices.Equal(slices.Collect(func(yield func(string) bool) {
		for _, member := range code {
			if !yield(member.path) {
				return
			}
		}
	}), slices.Collect(func(yield func(string) bool) {
		for _, row := range rows {
			if !yield(row.member) {
				return
			}
		}
	})) {
		problems = append(problems, title+": rows are not in the canonical order of the members")
	}
	return problems
}

func TestEveryContextRecordMemberHasASchemaRow(t *testing.T) {
	rows, versions := schemaMembers(t)
	listed := map[string]bool{}
	for _, record := range contextRecordSchemas {
		listed[record.title] = true
		for _, problem := range schemaProblems(record.title, record.shape, rows[record.title]) {
			t.Errorf("%s", problem)
		}
		if record.versions && !strings.Contains(versions[record.title], "`"+record.version+"`") {
			t.Errorf("%s: its version row does not name %s", record.title, record.version)
		}
	}
	for title := range rows {
		if !listed[title] {
			t.Errorf("%s: the spec table has no Go type in the schema list", title)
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
	members := memberPaths(reflect.TypeFor[shape](), "", false)
	if want := []schemaMember{{"kept", false}, {"dropped", true}, {"inner.code", false}}; !slices.Equal(members, want) {
		t.Fatalf("members = %v, want %v", members, want)
	}
	rows := func(cells ...string) []schemaRow {
		var result []schemaRow
		for i := 0; i < len(cells); i += 2 {
			result = append(result, schemaRow{cells[i], cells[i+1]})
		}
		return result
	}
	if got := schemaProblems("planted", reflect.TypeFor[shape](), rows("kept", "required", "dropped", "optional", "inner.code", "required")); len(got) != 0 {
		t.Fatalf("problems = %v", got)
	}
	got := schemaProblems("planted", reflect.TypeFor[shape](), rows("kept", "required", "inner.code", "required", "extra", "required"))
	want := []string{"planted: member dropped has no row", "planted: row extra names no member"}
	if !slices.Equal(got, want) {
		t.Fatalf("problems = %v, want %v", got, want)
	}
	got = schemaProblems("planted", reflect.TypeFor[shape](), rows("kept", "required", "dropped", "required", "inner.code", "required"))
	if len(got) != 1 || !strings.Contains(got[0], "contradicts its tag") {
		t.Fatalf("problems = %v", got)
	}
	got = schemaProblems("planted", reflect.TypeFor[shape](), rows("dropped", "optional", "kept", "required", "inner.code", "required"))
	if len(got) != 1 || !strings.Contains(got[0], "canonical order") {
		t.Fatalf("problems = %v", got)
	}
}

// This includes the private selection receipt shape, rather than its status
// presentation. Optional additions must state what a missing member means.
func TestEveryOptionalContextRecordMemberIsClassified(t *testing.T) {
	unused := map[string]string{
		"Registry.controller":              "No controller has been recorded.",
		"Context record.detachOnDelete":    "The deletion uses the ordinary verified directory purge.",
		"Context record.selectionSequence": "The context has no recorded selection head.",
		"Context record.selectionDigest":   "The context has no recorded selection head.",
		"Context record.selectionBase":     "The selection history begins at its first receipt.",
		"Media record.release.family":      "The entry does not declare a distribution family.",
		"Media record.release.version":     "The entry does not declare a release version.",
		"Media record.release.arch":        "The entry does not declare an architecture.",
	}
	for _, record := range contextRecordSchemas {
		for _, member := range memberPaths(record.shape, "", false) {
			if !member.optional {
				continue
			}
			key := record.title + "." + member.path
			if unused[key] == "" {
				t.Errorf("unclassified optional context record member %s", key)
			}
			delete(unused, key)
		}
	}
	for key := range unused {
		t.Errorf("classification of %s has no optional context record member", key)
	}
}
