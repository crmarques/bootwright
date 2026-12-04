package architecture_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// lifecycleFixedTypes are the values a lifecycle invocation fixes before it
// decides: the command an engine serves and the facts a decision read once.
// Nothing writes through them after: a phase that needs another command
// builds a new engine, and only readStanding builds the facts.
var lifecycleFixedTypes = []string{"command", "facts"}

// lifecycleFixedWrites names each statement of one file that writes through a
// fixed value: an assignment, op-assignment or step whose target's selector
// chain passes through a field named command or facts, or starts at a
// parameter or receiver of type command or facts.
func lifecycleFixedWrites(fileSet *token.FileSet, syntax *ast.File) []string {
	var writes []string
	for _, declaration := range syntax.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		fixed := map[string]string{}
		for _, list := range []*ast.FieldList{function.Recv, function.Type.Params} {
			if list == nil {
				continue
			}
			for _, field := range list.List {
				if named, ok := field.Type.(*ast.Ident); ok && slices.Contains(lifecycleFixedTypes, named.Name) {
					for _, name := range field.Names {
						fixed[name.Name] = named.Name
					}
				}
			}
		}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			var targets []ast.Expr
			switch node := node.(type) {
			case *ast.AssignStmt:
				if node.Tok != token.DEFINE {
					targets = node.Lhs
				}
			case *ast.IncDecStmt:
				targets = []ast.Expr{node.X}
			}
			for _, target := range targets {
				if through := lifecycleFixedThrough(target, fixed); through != "" {
					writes = append(writes, fmt.Sprintf("%s writes the fixed %s", fileSet.Position(target.Pos()), through))
				}
			}
			return true
		})
	}
	return writes
}

func lifecycleFixedThrough(target ast.Expr, fixed map[string]string) string {
	for target != nil {
		switch node := target.(type) {
		case *ast.SelectorExpr:
			if slices.Contains(lifecycleFixedTypes, node.Sel.Name) {
				return node.Sel.Name
			}
			target = node.X
		case *ast.IndexExpr:
			target = node.X
		case *ast.StarExpr:
			target = node.X
		case *ast.ParenExpr:
			target = node.X
		case *ast.Ident:
			return fixed[node.Name]
		default:
			return ""
		}
	}
	return ""
}

func TestLifecycleNeverWritesTheCommandOrTheFactsAfterFixingThem(t *testing.T) {
	fileSet := token.NewFileSet()
	for name, syntax := range lifecycleProductionFiles(t, fileSet) {
		for _, write := range lifecycleFixedWrites(fileSet, syntax) {
			t.Errorf("%s: %s", name, write)
		}
	}
}

func TestAPlantedWriteOfTheCommandOrTheFactsFails(t *testing.T) {
	const planted = `package lifecycle

func plant(s engine, d decider, read facts, asked command) {
	s.command.keepGoing = true
	s.command = command{}
	d.command.floor.clusters[0] = "c"
	read.held.finalizing = false
	read.states["a"] = "done"
	asked.keepGoing = true
	fixed := command{}
	fixed.keepGoing = true
	s.invocation = nil
	held := read.held
	held.additive = true
}
`
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "planted.go", planted, 0)
	if err != nil {
		t.Fatal(err)
	}
	writes := lifecycleFixedWrites(fileSet, syntax)
	if len(writes) != 6 || !strings.Contains(writes[0], "planted.go:4:2 writes the fixed command") || !strings.Contains(writes[3], "planted.go:7:2 writes the fixed facts") || !strings.Contains(writes[5], "planted.go:9:2 writes the fixed command") {
		t.Fatalf("the planted file holds 6 writes through a fixed value, the rule names %q", writes)
	}
}

func lifecycleProductionFiles(t *testing.T, fileSet *token.FileSet) map[string]*ast.File {
	t.Helper()
	entries, err := os.ReadDir(lifecycleDirectory)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]*ast.File{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		syntax, err := parser.ParseFile(fileSet, filepath.Join(lifecycleDirectory, name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = syntax
	}
	return files
}
