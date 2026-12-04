package architecture_test

import (
	"go/ast"
	"go/token"
	"testing"
)

// TestEveryAttemptStartsBehindTheRetryBoundary keeps the declared retry
// boundary one check no route goes around (OD33): the lifecycle engine calls
// the operation store's StartAttempt in one function, startAttempt, and only
// after that function read whether the block still waits on an observation.
func TestEveryAttemptStartsBehindTheRetryBoundary(t *testing.T) {
	starts := 0
	for _, source := range productionSources(t) {
		if source.owner != "internal/reconciliation/lifecycle" {
			continue
		}
		for _, declaration := range source.syntax.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			var checked, started token.Pos
			ast.Inspect(function.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch called := call.Fun.(type) {
				case *ast.Ident:
					if called.Name == "retryUnobserved" && checked == token.NoPos {
						checked = call.Pos()
					}
				case *ast.SelectorExpr:
					if called.Sel.Name == "StartAttempt" {
						started = call.Pos()
						starts++
						if function.Name.Name != "startAttempt" {
							t.Errorf("%s: %s starts an attempt itself; call startAttempt", source.fileSet.Position(call.Pos()), function.Name.Name)
						}
					}
				}
				return true
			})
			if started != token.NoPos && (checked == token.NoPos || checked > started) {
				t.Errorf("%s: %s starts an attempt before it reads whether the block waits on an observation", source.fileSet.Position(started), function.Name.Name)
			}
		}
	}
	if starts != 1 {
		t.Errorf("the lifecycle engine starts an attempt in %d places, want 1", starts)
	}
}
