package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// durableRecord is one kind of durable record the catalog names: the start of
// its row's first cell and the Go types that encode it, each a source and a
// type that source declares.
type durableRecord struct {
	row   string
	types [][2]string
}

// durableRecords lists every kind of durable record Bootwright keeps on the
// controller, in the order specs/contexts.md#durable-records lists them. A new
// record kind is added here and to that catalog together.
func durableRecords() []durableRecord {
	return []durableRecord{
		{"Registry", [][2]string{{"internal/workspace/contexts/contracts.go", "Registry"}}},
		{"Context record and directory identity", [][2]string{{"internal/workspace/contexts/contracts.go", "Record"}}},
		{"Mutation evidence", [][2]string{{"internal/reconciliation/evidence.go", "Evidence"}}},
		{"Desired revisions", [][2]string{{"internal/workspace/contextfs/records.go", "manifest"}}},
		{"Desired selection receipts", [][2]string{{"internal/workspace/contexts/selection_history.go", "SelectionReceipt"}}},
		{"Operation records", [][2]string{
			{"internal/reconciliation/operationstore/records.go", "Index"},
			{"internal/reconciliation/operationstore/records.go", "Operation"},
			{"internal/reconciliation/operationstore/records.go", "BlockRecord"},
			{"internal/reconciliation/operationstore/records.go", "Attempt"},
			{"internal/reconciliation/operationstore/suspension.go", "Suspension"},
		}},
		{"Apply invocation ledger", [][2]string{{"internal/reconciliation/operationstore/invocations.go", "invocationHistory"}}},
		{"Controller descriptor", [][2]string{{"internal/workspace/contexts/contracts.go", "ControllerDescriptor"}}},
		{"[Controller record]", [][2]string{{"internal/workspace/contextfs/controller_records.go", "controllerStateRecord"}}},
		{"[Tool areas]", [][2]string{{"internal/workspace/contextfs/controller_records.go", "controllerBundleReservation"}}},
		{"[Keyring]", [][2]string{{"internal/secrets/localkeyring/format.go", "indexRecord"}}},
		{"[Installer media]", [][2]string{{"internal/managedos/media.go", "MediaEntry"}}},
		{"[Artifact catalog]", [][2]string{{"internal/infrastructureservices/artifactcatalog/catalog.go", "Entry"}}},
		{"[Log root]", [][2]string{{"internal/reconciliation/operationstore/logs.go", "LogRecord"}, {"internal/workspace/contextfs/setup_runs_linux_amd64.go", "setupRun"}}},
	}
}

// hostRecords lists every record Bootwright keeps on a managed host, in the
// order specs/managed-os.md#host-side-records lists them.
var hostRecords = []string{
	"`/etc/bootwright/update.json`",
	"Receipts under `/etc/bootwright/provided-updates`",
	"`/etc/bootwright/provided-registration.json`",
	"`/etc/bootwright/provided-time.json`",
	"The install marker",
}

// catalogRows returns the first cell of each row of the table that follows a
// heading of a spec, and fails unless every row names an owner and what
// retires its entries.
func catalogRows(t *testing.T, spec, heading string, columns int) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", spec))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(data), "\n"+heading+"\n")
	if !found {
		t.Fatalf("%s has no heading %q", spec, heading)
	}
	section, _, _ = strings.Cut(section, "\n## ")
	var rows []string
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| ---") || strings.HasPrefix(line, "| Record |") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) != columns {
			t.Errorf("%s: the row %q has %d cells, want %d", spec, line, len(cells), columns)
			continue
		}
		for index, cell := range cells {
			if strings.TrimSpace(cell) == "" {
				t.Errorf("%s: the row %q leaves cell %d empty", spec, line, index+1)
			}
		}
		rows = append(rows, strings.TrimSpace(cells[0]))
	}
	return rows
}

// The record catalog lists exactly the durable record kinds this test names,
// each with an owner, a bound, a retirement and its exits, and each Go type
// that encodes one still exists; the host-side table lists exactly the host
// records. A record kind cannot be added to one without the other.
func TestTheRecordCatalogNamesEveryDurableRecordKind(t *testing.T) {
	rows := catalogRows(t, "specs/contexts.md", "## Durable records", 6)
	records := durableRecords()
	if len(rows) != len(records) {
		t.Errorf("specs/contexts.md#durable-records lists %d record kinds, and the test names %d: %q", len(rows), len(records), rows)
	}
	for index, record := range records {
		if index < len(rows) && !strings.HasPrefix(rows[index], record.row) {
			t.Errorf("row %d of the record catalog is %q, want one starting %q", index+1, rows[index], record.row)
		}
		for _, declared := range record.types {
			syntax, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", declared[0]), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			if !declaresType(syntax, declared[1]) {
				t.Errorf("%s no longer declares %s, which encodes the %s record", declared[0], declared[1], record.row)
			}
		}
	}
	if host := catalogRows(t, "specs/managed-os.md", "## Host-side records", 5); !slices.Equal(host, hostRecords) {
		t.Errorf("specs/managed-os.md#host-side-records lists %q, want %q", host, hostRecords)
	}
}

func declaresType(syntax *ast.File, name string) bool {
	for _, declaration := range syntax.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.TYPE {
			continue
		}
		for _, spec := range general.Specs {
			if spec.(*ast.TypeSpec).Name.Name == name {
				return true
			}
		}
	}
	return false
}
