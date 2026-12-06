package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// boundMaterialOwners read bound material as its runner, its accessor or its
// store; every other reader goes through lifecycle.BoundMaterial or
// lifecycle.BoundPart, or names lifecycle.ReopenBindings itself.
var boundMaterialOwners = []string{
	"internal/reconciliation/lifecycle",
	"internal/reconciliation/ansiblerunner",
	"internal/secrets",
}

// boundMaterialExceptions read an execution's material without the reopen
// remedy, each for its stated reason.
var boundMaterialExceptions = map[string]string{
	"internal/controller/clients/capability.go lentTrust":                "the apply never bound the mirror's trust anchor, so the remedy is the take-back, not a reopen",
	"internal/infrastructureservices/mirrorfill/releases.go lendRelease": "it clears the auth document it lent itself, which no binding holds",
}

// TestEveryGoReaderOfBoundMaterialNamesTheReopen keeps the bound-Secret rule
// (Bindings of a removal in the state reconciliation spec) for every reader
// in Go: a production function outside the owners that indexes an execution's
// Material to read it also names lifecycle.ReopenBindings, so a missing Secret
// refuses naming the command that reopens its bindings. A write of a lend the
// engine or a capability builds is no read.
func TestEveryGoReaderOfBoundMaterialNamesTheReopen(t *testing.T) {
	for _, source := range productionSources(t) {
		if ownsBoundMaterial(source.owner) {
			continue
		}
		for _, violation := range boundMaterialReaders(source.fileSet, source.path, source.syntax) {
			t.Error(violation)
		}
	}
}

func ownsBoundMaterial(owner string) bool {
	for _, prefix := range boundMaterialOwners {
		if owner == prefix || strings.HasPrefix(owner, prefix+"/") {
			return true
		}
	}
	return false
}

func boundMaterialReaders(fileSet *token.FileSet, path string, syntax *ast.File) []string {
	var violations []string
	for _, declaration := range syntax.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		written := map[ast.Expr]bool{}
		reopens := false
		var reads []ast.Expr
		ast.Inspect(function.Body, func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.AssignStmt:
				for _, target := range typed.Lhs {
					written[target] = true
				}
			case *ast.SelectorExpr:
				reopens = reopens || typed.Sel.Name == "ReopenBindings"
			case *ast.IndexExpr:
				if selector, ok := typed.X.(*ast.SelectorExpr); ok && selector.Sel.Name == "Material" {
					reads = append(reads, typed)
				}
			}
			return true
		})
		if reopens || boundMaterialExceptions[path+" "+function.Name.Name] != "" {
			continue
		}
		for _, read := range reads {
			if !written[read] {
				violations = append(violations, fileSet.Position(read.Pos()).String()+": "+function.Name.Name+" reads bound material without lifecycle.BoundMaterial, lifecycle.BoundPart or lifecycle.ReopenBindings")
			}
		}
	}
	return violations
}

func TestTheBoundMaterialCheckRefusesAPlantedReader(t *testing.T) {
	for name, planted := range map[string]struct {
		body string
		want bool
	}{
		"a bare read":       {body: "value, ok := e.Material[ref]; _, _ = value, ok", want: true},
		"a read and reopen": {body: "_, ok := e.Material[ref]; if !ok { _ = lifecycle.ReopenBindings(c, r) }"},
		"a lend's write":    {body: "e.Material[ref] = material"},
		"the accessor":      {body: "_, _ = lifecycle.BoundPart(e, ref, part)"},
	} {
		fileSet := token.NewFileSet()
		syntax, err := parser.ParseFile(fileSet, "planted.go", "package planted\nfunc read() {\n"+planted.body+"\n}\n", 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(boundMaterialReaders(fileSet, "internal/planted/planted.go", syntax)) != 0; got != planted.want {
			t.Errorf("%s: the check refused %t, want %t", name, got, planted.want)
		}
	}
}
