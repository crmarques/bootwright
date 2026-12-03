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
	{"Desired selections", reflect.TypeFor[desiredSelectionHistory]()},
	{"Desired selection", reflect.TypeFor[desiredSelection]()},
	{"Apply invocation", reflect.TypeFor[historyInvocation]()},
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

func historyLeaves(section string) map[string][]string {
	leaves := map[string][]string{}
	title := ""
	for _, line := range strings.Split(section, "\n") {
		if heading, ok := strings.CutPrefix(line, "### "); ok {
			title = heading
			continue
		}
		cells := strings.Split(line, "|")
		if title != "" && len(cells) > 2 && strings.HasPrefix(cells[1], " `") {
			leaves[title] = append(leaves[title], strings.Trim(strings.TrimSpace(cells[1]), "`"))
		}
	}
	return leaves
}

func jsonMembers(shape reflect.Type) []string {
	var members []string
	for index := range shape.NumField() {
		name, _, _ := strings.Cut(shape.Field(index).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			members = append(members, name)
		}
	}
	return members
}

func historyTableProblems(title string, shape reflect.Type, rows []string) []string {
	var problems []string
	members := jsonMembers(shape)
	for _, member := range members {
		if !slices.Contains(rows, member) {
			problems = append(problems, title+": member "+member+" has no row")
		}
	}
	for _, row := range rows {
		if !slices.Contains(members, row) {
			problems = append(problems, title+": row "+row+" names no member")
		}
	}
	if len(problems) == 0 && !slices.Equal(members, rows) {
		problems = append(problems, title+": rows are not in the order of the members")
	}
	return problems
}

func TestTheHistoryResultTablesMatchTheirShapes(t *testing.T) {
	leaves := historyLeaves(historyResultsSection(t))
	for _, table := range historyResultTables {
		for _, problem := range historyTableProblems(table.title, table.shape, leaves[table.title]) {
			t.Errorf("%s", problem)
		}
	}
}

func TestTheHistoryTableCheckNamesAMissingRowAnExtraRowAndAnOrderSlip(t *testing.T) {
	type shape struct {
		First  string `json:"first"`
		Second string `json:"second,omitempty"`
		Hidden string `json:"-"`
	}
	if got := historyTableProblems("planted", reflect.TypeFor[shape](), []string{"first", "second"}); len(got) != 0 {
		t.Fatalf("problems = %v", got)
	}
	got := historyTableProblems("planted", reflect.TypeFor[shape](), []string{"first", "extra"})
	want := []string{"planted: member second has no row", "planted: row extra names no member"}
	if !slices.Equal(got, want) {
		t.Fatalf("problems = %v, want %v", got, want)
	}
	got = historyTableProblems("planted", reflect.TypeFor[shape](), []string{"second", "first"})
	if len(got) != 1 || !strings.Contains(got[0], "order") {
		t.Fatalf("problems = %v", got)
	}
}

func TestTheInvocationOutcomeWordsAreListed(t *testing.T) {
	listed := historyLeaves(historyResultsSection(t))["Invocation outcomes"]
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
	return words
}
