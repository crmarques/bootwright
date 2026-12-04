package architecture_test

import (
	"go/ast"
	"testing"
)

// TestTheCompositionRootBuildsNoAdmissionClosure keeps the before-effect
// checks in the one Options.Admissions list (WP5.19): cmd/bootwright names
// each row as a value of its own type, and builds no closure that reads an
// admission request and no function that takes or returns another row to
// chain it.
func TestTheCompositionRootBuildsNoAdmissionClosure(t *testing.T) {
	read := false
	for _, source := range productionSources(t) {
		if source.owner != "cmd/bootwright" {
			continue
		}
		read = true
		ast.Inspect(source.syntax, func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.FuncLit:
				if mentionsAdmission(typed.Type) {
					t.Errorf("%s: a closure reads an admission request; declare the row as a type in Options.Admissions", source.fileSet.Position(typed.Pos()))
				}
			case *ast.FuncDecl:
				if typed.Recv == nil && (fieldsMention(typed.Type.Params, "AdmissionCheck") || fieldsMention(typed.Type.Results, "AdmissionCheck")) {
					t.Errorf("%s: %s chains an admission row; list each row once in Options.Admissions", source.fileSet.Position(typed.Pos()), typed.Name.Name)
				}
			case *ast.TypeSpec:
				if _, function := typed.Type.(*ast.FuncType); function && mentionsAdmission(typed.Type) {
					t.Errorf("%s: %s is a function type over an admission request", source.fileSet.Position(typed.Pos()), typed.Name.Name)
				}
			case *ast.SelectorExpr:
				switch typed.Sel.Name {
				case "ApplyAdmission", "ListenerAdmission", "BlockAdmission", "PlanInspection":
					t.Errorf("%s: %s names a retired admission chain", source.fileSet.Position(typed.Pos()), typed.Sel.Name)
				}
			}
			return true
		})
	}
	if !read {
		t.Fatal("no source of cmd/bootwright was read")
	}
}

func mentionsAdmission(function ast.Expr) bool {
	typed, ok := function.(*ast.FuncType)
	return ok && (fieldsMention(typed.Params, "AdmissionRequest") || fieldsMention(typed.Results, "AdmissionCheck"))
}

func fieldsMention(fields *ast.FieldList, name string) bool {
	if fields == nil {
		return false
	}
	for _, field := range fields.List {
		found := false
		ast.Inspect(field.Type, func(node ast.Node) bool {
			if selector, ok := node.(*ast.SelectorExpr); ok && selector.Sel.Name == name {
				found = true
			}
			return !found
		})
		if found {
			return true
		}
	}
	return false
}
