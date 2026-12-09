package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

var historyResultTables = []struct {
	title string
	shape reflect.Type
}{
	{"History object", reflect.TypeFor[historyResult]()},
	{"Compacted history", reflect.TypeFor[historyCompaction]()},
	{"Lingering holding", reflect.TypeFor[historyLingering]()},
	{"Desired selections", reflect.TypeFor[desiredSelectionHistory]()},
	{"Desired selection", reflect.TypeFor[desiredSelection]()},
	{"Journalled command", reflect.TypeFor[historyInvocation]()},
	{"Invocation preparation", reflect.TypeFor[historyPreparation]()},
	{"Linked operation", reflect.TypeFor[historyOperation]()},
	{"Block history", reflect.TypeFor[historyBlock]()},
	{"Attempt", reflect.TypeFor[historyAttempt]()},
}

func historyResultsSection(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "specs", "cli", "output.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(data), "\n## History results\n")
	if !found {
		t.Fatal("specs/cli/output.md has no History results section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	return section
}

type historyRow struct{ name, present string }

func (row historyRow) optional() bool { return !strings.HasPrefix(row.present, "always") }

// historyLeaves reads the rows of each table of the section, by its heading,
// and the headings whose table is a member table.
func historyLeaves(section string) (map[string][]historyRow, []string) {
	leaves := map[string][]historyRow{}
	var memberTables []string
	title := ""
	for _, line := range strings.Split(section, "\n") {
		if heading, ok := strings.CutPrefix(line, "### "); ok {
			title = heading
			continue
		}
		cells := strings.Split(line, "|")
		if title != "" && len(cells) > 3 && strings.TrimSpace(cells[1]) == "Member" {
			memberTables = append(memberTables, title)
		}
		if title != "" && len(cells) > 2 && strings.HasPrefix(cells[1], " `") {
			row := historyRow{name: strings.Trim(strings.TrimSpace(cells[1]), "`")}
			if len(cells) == 5 {
				row.present = strings.TrimSpace(cells[3])
			}
			leaves[title] = append(leaves[title], row)
		}
	}
	return leaves, memberTables
}

func jsonMembers(shape reflect.Type) []historyRow {
	var members []historyRow
	for index := range shape.NumField() {
		name, options, _ := strings.Cut(shape.Field(index).Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		present := "always"
		if strings.Contains(options, "omitempty") || strings.Contains(options, "omitzero") {
			present = "when"
		}
		members = append(members, historyRow{name, present})
	}
	return members
}

func historyTableProblems(title string, shape reflect.Type, rows []historyRow) []string {
	var problems []string
	members := jsonMembers(shape)
	find := func(list []historyRow, name string) (historyRow, bool) {
		at := slices.IndexFunc(list, func(row historyRow) bool { return row.name == name })
		if at < 0 {
			return historyRow{}, false
		}
		return list[at], true
	}
	for _, member := range members {
		row, found := find(rows, member.name)
		switch {
		case !found:
			problems = append(problems, title+": member "+member.name+" has no row")
		case row.optional() != member.optional():
			problems = append(problems, title+": member "+member.name+" is presented as \""+row.present+"\", which contradicts its tag")
		}
	}
	for _, row := range rows {
		if _, found := find(members, row.name); !found {
			problems = append(problems, title+": row "+row.name+" names no member")
		}
	}
	names := func(list []historyRow) []string {
		var result []string
		for _, row := range list {
			result = append(result, row.name)
		}
		return result
	}
	if len(problems) == 0 && !slices.Equal(names(members), names(rows)) {
		problems = append(problems, title+": rows are not in the order of the members")
	}
	return problems
}

func TestTheHistoryResultTablesMatchTheirShapes(t *testing.T) {
	leaves, memberTables := historyLeaves(historyResultsSection(t))
	listed := map[string]bool{}
	for _, table := range historyResultTables {
		listed[table.title] = true
		for _, problem := range historyTableProblems(table.title, table.shape, leaves[table.title]) {
			t.Errorf("%s", problem)
		}
	}
	for _, title := range memberTables {
		if !listed[title] {
			t.Errorf("%s: the spec table has no Go type in the table list", title)
		}
	}
}

func TestTheHistoryTableCheckNamesAMissingRowAnExtraRowAnOrderSlipAndAPresenceSlip(t *testing.T) {
	type shape struct {
		First  string `json:"first"`
		Second string `json:"second,omitempty"`
		Hidden string `json:"-"`
	}
	rows := func(cells ...string) []historyRow {
		var result []historyRow
		for i := 0; i < len(cells); i += 2 {
			result = append(result, historyRow{cells[i], cells[i+1]})
		}
		return result
	}
	if got := historyTableProblems("planted", reflect.TypeFor[shape](), rows("first", "always", "second", "when set")); len(got) != 0 {
		t.Fatalf("problems = %v", got)
	}
	got := historyTableProblems("planted", reflect.TypeFor[shape](), rows("first", "always", "extra", "always"))
	want := []string{"planted: member second has no row", "planted: row extra names no member"}
	if !slices.Equal(got, want) {
		t.Fatalf("problems = %v, want %v", got, want)
	}
	got = historyTableProblems("planted", reflect.TypeFor[shape](), rows("second", "when set", "first", "always"))
	if len(got) != 1 || !strings.Contains(got[0], "order") {
		t.Fatalf("problems = %v", got)
	}
	got = historyTableProblems("planted", reflect.TypeFor[shape](), rows("first", "always", "second", "always"))
	if len(got) != 1 || !strings.Contains(got[0], "contradicts its tag") {
		t.Fatalf("problems = %v", got)
	}
}

func TestTheInvocationOutcomeWordsAreListed(t *testing.T) {
	leaves, _ := historyLeaves(historyResultsSection(t))
	var listed []string
	for _, row := range leaves["Invocation outcomes"] {
		listed = append(listed, row.name)
	}
	for outcome := operationstore.InvocationOpen; outcome <= operationstore.InvocationUnknown; outcome++ {
		if !slices.Contains(listed, outcome.String()) {
			t.Errorf("the outcome %q has no row in the invocation outcomes table", outcome.String())
		}
	}
	for _, word := range listed {
		if !slices.Contains(invocationOutcomeWords(), word) {
			t.Errorf("the invocation outcomes table lists %q, which no outcome prints", word)
		}
	}
}

func invocationOutcomeWords() []string {
	var words []string
	for outcome := operationstore.InvocationOpen; outcome <= operationstore.InvocationUnknown; outcome++ {
		words = append(words, outcome.String())
	}
	return append(words, interruptedOutcome)
}
