package architecture_test

import (
	"go/ast"
	"go/token"
	"testing"
)

// TestEveryAttemptStartsBehindTheRetryBoundary keeps the declared retry
// boundary one check no route goes around (OD33): the lifecycle engine
// references the operation store's StartAttempt in one function, startAttempt,
// and only after that function read whether the block still waits on an
// observation. Any selector of that name counts, a call, a method value or a
// reference in a package-level function literal alike.
func TestEveryAttemptStartsBehindTheRetryBoundary(t *testing.T) {
	starts := 0
	for _, source := range productionSources(t) {
		switch source.owner {
		case "internal/reconciliation/lifecycle":
			for _, declaration := range source.syntax.Decls {
				enclosing := ""
				if function, ok := declaration.(*ast.FuncDecl); ok {
					enclosing = function.Name.Name
				}
				var checked, started token.Pos
				ast.Inspect(declaration, func(node ast.Node) bool {
					switch found := node.(type) {
					case *ast.CallExpr:
						if called, ok := found.Fun.(*ast.Ident); ok && called.Name == "retryUnobserved" && checked == token.NoPos {
							checked = found.Pos()
						}
					case *ast.SelectorExpr:
						if found.Sel.Name == "StartAttempt" {
							started = found.Pos()
							starts++
							if enclosing != "startAttempt" {
								t.Errorf("%s: %q references StartAttempt itself; call startAttempt", source.fileSet.Position(found.Pos()), enclosing)
							}
						}
					}
					return true
				})
				if started != token.NoPos && (checked == token.NoPos || checked > started) {
					t.Errorf("%s: %q starts an attempt before it reads whether the block waits on an observation", source.fileSet.Position(started), enclosing)
				}
			}
		case "internal/reconciliation/operationstore":
			for _, declaration := range source.syntax.Decls {
				method := ""
				if function, ok := declaration.(*ast.FuncDecl); ok && function.Recv != nil {
					method = function.Name.Name
				}
				ast.Inspect(declaration, func(node ast.Node) bool {
					if found, ok := node.(*ast.SelectorExpr); ok && found.Sel.Name == "StartAttempt" && method != "StartAttempt" {
						t.Errorf("%s: the operation store references its own StartAttempt outside that method", source.fileSet.Position(found.Pos()))
					}
					return true
				})
			}
		}
	}
	if starts != 1 {
		t.Errorf("the lifecycle engine references StartAttempt in %d places, want 1", starts)
	}
}
