package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
)

// TestEveryAttemptStartsBehindTheRetryBoundary keeps the declared retry
// boundary and the frozen order one check no route goes around (OD33, WP7.1):
// the lifecycle engine references the operation store's StartAttempt in one
// function, startAttempt, and only after that function read whether the block
// still waits on an observation and whether its own state and its frozen
// dependencies admit the start. Any selector of that name counts, a call, a
// method value or a reference in a package-level function literal alike.
func TestEveryAttemptStartsBehindTheRetryBoundary(t *testing.T) {
	starts := 0
	for _, source := range productionSources(t) {
		switch source.owner {
		case "internal/reconciliation/lifecycle":
			violations, found := attemptStartViolations(source.fileSet, source.syntax)
			starts += found
			for _, violation := range violations {
				t.Error(violation)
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

func TestTheAttemptStartCheckRefusesAStartBehindNoGuard(t *testing.T) {
	cases := map[string]struct {
		body string
		want string
	}{
		"both guards first": {body: "retryUnobserved(); startAdmitted(); store.StartAttempt()"},
		"no retry boundary": {body: "startAdmitted(); store.StartAttempt()", want: "waits on an observation"},
		"no start guard":    {body: "retryUnobserved(); store.StartAttempt()", want: "frozen dependencies admit"},
		"start guard after": {body: "retryUnobserved(); store.StartAttempt(); startAdmitted()", want: "frozen dependencies admit"},
	}
	for name, planted := range cases {
		fileSet := token.NewFileSet()
		syntax, err := parser.ParseFile(fileSet, "planted.go", "package lifecycle\nfunc startAttempt() { "+planted.body+" }\n", 0)
		if err != nil {
			t.Fatal(err)
		}
		violations, starts := attemptStartViolations(fileSet, syntax)
		if starts != 1 {
			t.Errorf("%s: %d starts found, want 1", name, starts)
		}
		matched := slices.ContainsFunc(violations, func(violation string) bool { return planted.want != "" && strings.Contains(violation, planted.want) })
		if planted.want == "" && len(violations) != 0 || planted.want != "" && (!matched || len(violations) != 1) {
			t.Errorf("%s: violations = %q, want one naming %q", name, violations, planted.want)
		}
	}
}

func attemptStartViolations(fileSet *token.FileSet, syntax *ast.File) ([]string, int) {
	var violations []string
	starts := 0
	for _, declaration := range syntax.Decls {
		enclosing := ""
		if function, ok := declaration.(*ast.FuncDecl); ok {
			enclosing = function.Name.Name
		}
		var checked, admitted, started token.Pos
		ast.Inspect(declaration, func(node ast.Node) bool {
			switch found := node.(type) {
			case *ast.CallExpr:
				if called, ok := found.Fun.(*ast.Ident); ok && called.Name == "retryUnobserved" && checked == token.NoPos {
					checked = found.Pos()
				}
				if called, ok := found.Fun.(*ast.Ident); ok && called.Name == "startAdmitted" && admitted == token.NoPos {
					admitted = found.Pos()
				}
			case *ast.SelectorExpr:
				if found.Sel.Name == "StartAttempt" {
					started = found.Pos()
					starts++
					if enclosing != "startAttempt" {
						violations = append(violations, fileSet.Position(found.Pos()).String()+": \""+enclosing+"\" references StartAttempt itself; call startAttempt")
					}
				}
			}
			return true
		})
		if started == token.NoPos {
			continue
		}
		if checked == token.NoPos || checked > started {
			violations = append(violations, fileSet.Position(started).String()+": \""+enclosing+"\" starts an attempt before it reads whether the block waits on an observation")
		}
		if admitted == token.NoPos || admitted > started {
			violations = append(violations, fileSet.Position(started).String()+": \""+enclosing+"\" starts an attempt before it reads whether the block's state and its frozen dependencies admit the start")
		}
	}
	return violations, starts
}
