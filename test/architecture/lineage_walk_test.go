package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestNoLoopFollowsALineageLinkOutsideTheWalker(t *testing.T) {
	tree, err := listedSourceTree(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, violation := range lineageLoops(t, tree) {
		t.Errorf("%s assigns an operation link in a loop outside the lineage walker", violation)
	}

	const planted = "internal/reconciliation/lifecycle/reader.go"
	fixture := fstest.MapFS{
		planted: {Data: []byte(`package lifecycle
func read(op Operation) { for id := op.Predecessor; id != ""; { break } }
func readThroughCall(op Operation) { for { op, err = store.ReadOperation(ctx, op.Predecessor) } }
`)},
		"internal/reconciliation/operationstore/lineage.go": {
			Data: []byte("package operationstore\nfunc walk(op Operation) { for id := op.Restores; id != \"\"; { break } }\n"),
		},
	}
	if got := lineageLoops(t, fixture); len(got) != 2 || !strings.HasPrefix(got[0], planted+":") || !strings.HasPrefix(got[1], planted+":") {
		t.Fatalf("private lineage loop plant: %v", got)
	}
}

func lineageLoops(t *testing.T, tree fs.FS) []string {
	t.Helper()
	var found []string
	err := fs.WalkDir(tree, "internal/reconciliation", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") ||
			name == "internal/reconciliation/operationstore/lineage.go" || name == "internal/reconciliation/lifecycle/history.go" {
			return err
		}
		data, err := fs.ReadFile(tree, name)
		if err != nil {
			return err
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, name, data, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch node.(type) {
			case *ast.ForStmt, *ast.RangeStmt:
				ast.Inspect(node, func(inner ast.Node) bool {
					if assignment, ok := inner.(*ast.AssignStmt); ok && assignsLineageLink(assignment) {
						found = append(found, set.Position(assignment.Pos()).String())
						return false
					}
					return true
				})
				return false
			default:
				return true
			}
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func assignsLineageLink(assignment *ast.AssignStmt) bool {
	for _, value := range assignment.Rhs {
		if isLineageLink(value) {
			return true
		}
		call, ok := value.(*ast.CallExpr)
		if !ok {
			continue
		}
		read, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || read.Sel.Name != "ReadOperation" && read.Sel.Name != "readOperation" {
			continue
		}
		for _, argument := range call.Args {
			if isLineageLink(argument) {
				return true
			}
		}
	}
	return false
}

func isLineageLink(expression ast.Expr) bool {
	selector, ok := expression.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch selector.Sel.Name {
	case "Predecessor", "Restores", "Replaces":
		return true
	default:
		return false
	}
}
