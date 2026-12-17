package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Gates ask engine.State.OpenIntents, so a new kind of open intent cannot be
// forgotten. Only the providers that write the intents read the fields.
func TestOpenIntentGates(t *testing.T) {
	for _, dir := range []string{"internal/cli", "internal/workspace"} {
		files, err := filepath.Glob(filepath.Join("../..", dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatal(dir, err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			fset := token.NewFileSet()
			tree, err := parser.ParseFile(fset, file, data, 0)
			if err != nil {
				t.Fatal(err)
			}
			calls := map[ast.Expr]bool{}
			ast.Inspect(tree, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					calls[c.Fun] = true
				}
				return true
			})
			ast.Inspect(tree, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok || calls[sel] || sel.Sel.Name != "Replacement" && sel.Sel.Name != "Rotation" {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Obj == nil && (pkg.Name == "engine" || pkg.Name == "workspace" || pkg.Name == "providers") {
					return true
				}
				t.Errorf("%s: read State.%s through OpenIntents()", fset.Position(sel.Pos()), sel.Sel.Name)
				return true
			})
		}
	}
}
