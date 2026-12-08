package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// The accepted terminals and defect stops tables of the state owner are the
// composed catalog's abandon-context and none stops, row for row, so a new
// stop whose only exit is deleting the context, or that no command recovers,
// is listed where an operator reads the dead ends. Run with -update
// to write the generated tables.
func TestTheDeadEndTablesAreTheCatalogs(t *testing.T) {
	path := filepath.Join("..", "..", "specs", "state-reconciliation.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, table := range []struct {
		heading      string
		recovery     diagnostics.Recovery
		header       string
		excludesCode func(string) bool
	}{
		{"### Accepted terminals", diagnostics.RecoveryAbandonContext, "| Stop | The standing it leaves | Its exit |", nil},
		{"#### Defect codes A through M", diagnostics.RecoveryNone, "| Stop | What stopped |", func(code string) bool { return code >= "n" }},
		{"#### Defect codes N through Z", diagnostics.RecoveryNone, "| Stop | What stopped |", func(code string) bool { return code < "n" }},
	} {
		want := deadEndTable(table.header, table.recovery, table.excludesCode)
		start := strings.Index(text, table.heading+"\n")
		if start < 0 {
			t.Fatalf("%s holds no %q heading", path, table.heading)
		}
		body := text[start:]
		from := strings.Index(body, "\n| ")
		if from < 0 {
			t.Fatalf("%q holds no table", table.heading)
		}
		to := strings.Index(body[from+1:], "\n\n")
		if to < 0 {
			to = len(body) - from - 1
		}
		got := body[from+1 : from+1+to]
		if got != want {
			if *update {
				text = text[:start] + body[:from+1] + want + body[from+1+to:]
				continue
			}
			t.Errorf("%q is not the catalog's %s stops; run go test ./cmd/bootwright -run TestTheDeadEndTablesAreTheCatalogs -update", table.heading, table.recovery)
		}
	}
	if *update {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func deadEndTable(header string, recovery diagnostics.Recovery, excludesCode func(string) bool) string {
	columns := strings.Count(header, "|") - 1
	rows := []string{header, "|" + strings.Repeat(" --- |", columns)}
	stops := slices.DeleteFunc(stopCatalog(), func(stop diagnostics.Stop) bool {
		if excludesCode != nil && excludesCode(stop.Code) {
			return true
		}
		if recovery == diagnostics.RecoveryAbandonContext {
			return !stop.Terminal()
		}
		return stop.Recovered() != recovery
	})
	slices.SortFunc(stops, func(a, b diagnostics.Stop) int { return strings.Compare(a.Code, b.Code) })
	for _, stop := range stops {
		row := "| `" + stop.Code + "` | " + stop.Meaning + " |"
		if columns == 3 {
			row += " " + stop.Remedy + " |"
		}
		rows = append(rows, row)
	}
	return strings.Join(rows, "\n")
}
