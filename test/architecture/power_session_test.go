package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
)

// powerOwners are the only production owners that may name the registered
// Machine drive: the engine's power session and the composition that wires it.
var powerOwners = []string{"internal/reconciliation/lifecycle", "cmd/bootwright"}

func powerSelections(sources []sourceFile) ([]string, int) {
	var found []string
	capabilities := 0
	for _, source := range sources {
		if slices.Contains(powerOwners, source.owner) {
			continue
		}
		if strings.HasPrefix(source.owner, "internal/") {
			capabilities++
		}
		ast.Inspect(source.syntax, func(node ast.Node) bool {
			if selector, ok := node.(*ast.SelectorExpr); ok && (selector.Sel.Name == "PowerMachine" || selector.Sel.Name == "DriveMachine") {
				found = append(found, source.fileSet.Position(selector.Pos()).String()+" selects "+selector.Sel.Name)
			}
			return true
		})
	}
	return found, capabilities
}

// TestNoCapabilityPackageCallsPowerMachine keeps every power-on with the
// engine session: no production source outside the lifecycle engine and its
// composition selects a Machine drive, and a planted source that does is found.
func TestNoCapabilityPackageCallsPowerMachine(t *testing.T) {
	found, read := powerSelections(productionSources(t))
	if read == 0 {
		t.Fatal("no capability package source was read")
	}
	for _, selection := range found {
		t.Errorf("%s; only the engine's power session powers a Machine", selection)
	}
	fileSet := token.NewFileSet()
	planted, err := parser.ParseFile(fileSet, "planted.go", "package ceph\nfunc f(e any) { e.PowerMachine(nil, \"m\", true); e.DriveMachine() }\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	if found, _ := powerSelections([]sourceFile{{path: "planted.go", owner: "internal/storage/ceph", syntax: planted, fileSet: fileSet}}); len(found) != 2 {
		t.Fatalf("the planted capability source reports %v", found)
	}
}
