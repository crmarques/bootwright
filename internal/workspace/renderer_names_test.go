package workspace

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
)

// Proves: COMPATIBILITY-7
func TestRendererNamesAgree(t *testing.T) {
	field, _ := reflect.TypeFor[api.ContentStep]().FieldByName("Renderer")
	enum := strings.Split(field.Tag.Get("enum"), ",")
	slices.Sort(enum)
	if len(enum) < 2 {
		t.Fatalf("api renderer enum is unreadable: %q", field.Tag)
	}
	if got := slices.Sorted(maps.Keys(rendererPolicy)); !slices.Equal(got, enum) {
		t.Fatalf("rendererPolicy %v differs from the api renderer enum %v", got, enum)
	}
	if got := []string{string(delivery.Helm), string(delivery.Kustomize)}; !slices.Equal(slices.Sorted(slices.Values(got)), enum) {
		t.Fatalf("delivery renderer constants %v differ from the api renderer enum %v", got, enum)
	}

	file, err := parser.ParseFile(token.NewFileSet(), "../renderer/render.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var cases []string
	ast.Inspect(file, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		sel, ok := sw.Tag.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Renderer" {
			return true
		}
		for _, clause := range sw.Body.List {
			for _, expr := range clause.(*ast.CaseClause).List {
				if lit, ok := expr.(*ast.BasicLit); ok {
					name, _ := strconv.Unquote(lit.Value)
					cases = append(cases, name)
				}
			}
		}
		return false
	})
	slices.Sort(cases)
	want := append(slices.Clone(enum), string(delivery.Directory))
	slices.Sort(want)
	if !slices.Equal(cases, want) {
		t.Fatalf("renderer.Render cases %v differ from the api renderer enum plus directory %v", cases, want)
	}
}
