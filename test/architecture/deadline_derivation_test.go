package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"testing"
)

// literalDeadlineLedger lists the files still passing a deadline the engine's
// run deadline rule does not derive. It only shrinks: each entry is a family
// whose deadline has not moved onto a frozen bound yet.
var literalDeadlineLedger = []string{
	"internal/containercluster/agentinstall/admin_credentials.go",
	"internal/machine/power/registered.go",
	"internal/managedos/diskdiscovery/capability.go",
	"internal/managedos/hostfirewall/capability.go",
	"internal/managedos/installation/tree.go",
	"internal/managedos/physicalerase/capability.go",
	"internal/managedos/physicalerase/relaxation.go",
	"internal/managedos/providedhostname/capability.go",
	"internal/managedos/providedregistration/capability.go",
	"internal/managedos/providedtime/capability.go",
	"internal/managedos/providedupdate/capability.go",
	"internal/storage/ceph/admin_credentials.go",
	"internal/storage/ceph/export.go",
	"internal/storage/ceph/host.go",
	"internal/storage/ceph/image.go",
	"internal/storage/ceph/materials.go",
	"internal/storage/ceph/replication.go",
	"internal/storage/ceph/signon.go",
	"internal/storage/ceph/smb.go",
	"internal/substrate/kubevirt/capability.go",
	"internal/substrate/kubevirt/lend.go",
	"internal/substrate/kubevirt/root_reset.go",
	"internal/substrate/kubevirt/start_power.go",
	"internal/substrate/vsphere/capability.go",
}

var deadlineCarriers = []string{"Invocation", "RunRequest", "Config"}

// literalDeadlines names each Deadline a carrier literal sets from anything
// but a derived bound: a Deadline() method call, or a Config passing one on.
func literalDeadlines(syntax *ast.File) int {
	found := 0
	ast.Inspect(syntax, func(node ast.Node) bool {
		literal, ok := node.(*ast.CompositeLit)
		if !ok {
			return true
		}
		carrier, ok := literal.Type.(*ast.SelectorExpr)
		if !ok || !slices.Contains(deadlineCarriers, carrier.Sel.Name) {
			return true
		}
		for _, element := range literal.Elts {
			field, ok := element.(*ast.KeyValueExpr)
			if key, named := field.Key.(*ast.Ident); !ok || !named || key.Name != "Deadline" {
				continue
			}
			if !derivedDeadline(field.Value) {
				found++
			}
		}
		return true
	})
	return found
}

func derivedDeadline(value ast.Expr) bool {
	if call, ok := value.(*ast.CallExpr); ok {
		selector, ok := call.Fun.(*ast.SelectorExpr)
		return ok && selector.Sel.Name == "Deadline" && len(call.Args) == 0
	}
	selector, ok := value.(*ast.SelectorExpr)
	return ok && selector.Sel.Name == "Deadline"
}

// TestNoCapabilityPassesALiteralDeadline holds every capability to the run
// deadline rule: a deadline is its frozen request's derived bound, never a
// literal or a code constant, outside the families the ledger still names.
func TestNoCapabilityPassesALiteralDeadline(t *testing.T) {
	offending := map[string]bool{}
	for _, source := range productionSources(t) {
		if source.owner == "internal/reconciliation/lifecycle" || source.owner == "internal/reconciliation/ansiblerunner" {
			continue
		}
		if literalDeadlines(source.syntax) > 0 {
			offending[source.path] = true
		}
	}
	for path := range offending {
		if !slices.Contains(literalDeadlineLedger, path) {
			t.Errorf("%s passes a deadline its request's bound does not derive; derive it from frozen budgets", path)
		}
	}
	for _, path := range literalDeadlineLedger {
		if !offending[path] {
			t.Errorf("%s derives every deadline now; remove it from literalDeadlineLedger", path)
		}
	}
}

func TestTheLiteralDeadlineCheckFindsAPlantedConstant(t *testing.T) {
	const planted = `package a

import "time"

func run() {
	_ = lifecycle.Invocation{Deadline: time.Hour}
	_ = lifecycle.Invocation{Deadline: request.Bound().Deadline()}
	_ = driver.Config{Deadline: config.Deadline}
	_ = lifecycle.RunRequest{Deadline: fixedDeadline}
}
`
	syntax, err := parser.ParseFile(token.NewFileSet(), "a.go", planted, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := literalDeadlines(syntax); got != 2 {
		t.Fatalf("the check found %d literal deadlines, want the 2 planted", got)
	}
}
