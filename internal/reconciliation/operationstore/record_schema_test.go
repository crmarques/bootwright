package operationstore

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	recordSchemasSection  = "## Record schemas"
	journalSchemasSection = "## Journal record schemas"
)

// schemaLeaves are the leaves of the Record schemas section, each with the Go
// type its Member column must list and the version constant it names.
var schemaLeaves = []struct {
	title    string
	shape    reflect.Type
	constant string
}{
	{"Index", reflect.TypeFor[Index](), "IndexVersion"},
	{"Operation", reflect.TypeFor[operationRegistration](), "OperationVersion"},
	{"Operation status", reflect.TypeFor[operationStatus](), "operationStatusVersion"},
	{"Plan", reflect.TypeFor[reconciliation.Plan](), ""},
	{"Block record", reflect.TypeFor[BlockRecord](), "BlockRecordVersion"},
	{"Attempt and resolution", reflect.TypeFor[Attempt](), "AttemptVersion"},
	{"Journal event", reflect.TypeFor[journalEvent](), "JournalVersion"},
	{"Journal horizon", reflect.TypeFor[journalHorizon](), "JournalVersion"},
	{"History summary", reflect.TypeFor[HistorySummary](), "HistorySummaryVersion"},
	{"Sign-on suspension", reflect.TypeFor[Suspension](), "SuspensionVersion"},
	{"Root reset", reflect.TypeFor[RootReset](), "RootResetVersion"},
}

// schemaTables returns the text of each record schema leaf by title.
func schemaTables(spec string) map[string]string {
	leaves := map[string]string{}
	inSection, title := false, ""
	for _, line := range strings.Split(spec, "\n") {
		switch {
		case strings.HasPrefix(line, "## "):
			heading := strings.TrimSpace(line)
			inSection, title = heading == recordSchemasSection || heading == journalSchemasSection, ""
		case inSection && strings.HasPrefix(line, "### "):
			title = strings.TrimSpace(strings.TrimPrefix(line, "### "))
			leaves[title] = ""
		case inSection && title != "":
			leaves[title] += line + "\n"
		}
	}
	return leaves
}

// schemaMembers lists the Member column of a leaf's table.
func schemaMembers(leaf string) []string {
	var members []string
	for _, line := range strings.Split(leaf, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 3 || !strings.HasPrefix(strings.TrimSpace(cells[1]), "`.") {
			continue
		}
		members = append(members, strings.Trim(strings.TrimSpace(cells[1]), "`"))
	}
	return members
}

// schemaProblems names each member the shape encodes that the table lacks, and
// each row the shape does not encode or the table lists twice.
func schemaProblems(title string, members []string, shape reflect.Type) []string {
	var problems []string
	paths := keyPaths(shape, "")
	for _, path := range paths {
		if !slices.Contains(members, path) {
			problems = append(problems, title+": no row for "+path)
		}
	}
	seen := map[string]bool{}
	for _, member := range members {
		if !slices.Contains(paths, member) {
			problems = append(problems, title+": row "+member+" is no member of the record")
		}
		if seen[member] {
			problems = append(problems, title+": row "+member+" is listed twice")
		}
		seen[member] = true
	}
	return problems
}

// TestEveryRecordMemberHasASchemaRow holds each record's member table in
// specs/state-reconciliation.md to the JSON members its Go type encodes, in
// both directions.
func TestEveryRecordMemberHasASchemaRow(t *testing.T) {
	data, err := os.ReadFile("../../../specs/state-reconciliation.md")
	if err != nil {
		t.Fatal(err)
	}
	tables := schemaTables(string(data))
	if len(tables) != len(schemaLeaves) {
		t.Errorf("%s holds %d leaves, want the %d records", recordSchemasSection, len(tables), len(schemaLeaves))
	}
	for _, leaf := range schemaLeaves {
		text, found := tables[leaf.title]
		if !found {
			t.Errorf("%s has no leaf %q", recordSchemasSection, leaf.title)
			continue
		}
		for _, problem := range schemaProblems(leaf.title, schemaMembers(text), leaf.shape) {
			t.Error(problem)
		}
		if leaf.constant != "" && !strings.Contains(text, "`operationstore."+leaf.constant+"`") {
			t.Errorf("%s: the leaf does not name `operationstore.%s`", leaf.title, leaf.constant)
		}
	}
}

type schemaShape struct {
	Kept  string `json:"kept"`
	Inner *struct {
		Code string `json:"code"`
	} `json:"inner,omitempty"`
	Raw json.RawMessage `json:"raw"`
}

func TestASchemaTableMissingAMemberFails(t *testing.T) {
	got := schemaProblems("s", []string{".kept", ".inner", ".raw"}, reflect.TypeFor[schemaShape]())
	if want := []string{"s: no row for .inner.code"}; !slices.Equal(got, want) {
		t.Fatalf("problems = %q, want %q", got, want)
	}
}

func TestASchemaTableWithAnExtraMemberFails(t *testing.T) {
	got := schemaProblems("s", []string{".kept", ".inner", ".inner.code", ".raw", ".gone", ".kept"}, reflect.TypeFor[schemaShape]())
	want := []string{"s: row .gone is no member of the record", "s: row .kept is listed twice"}
	if !slices.Equal(got, want) {
		t.Fatalf("problems = %q, want %q", got, want)
	}
}
