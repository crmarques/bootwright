package architecture

import (
	"go/ast"
	"go/token"
	"slices"
	"sort"
	"testing"
)

func engineNames(t *testing.T) (names map[string]bool, interfaces map[string][]string) {
	t.Helper()
	fset := token.NewFileSet()
	names, interfaces = map[string]bool{}, map[string][]string{}
	for _, rel := range goFiles(t, "internal/engine", false) {
		for _, decl := range parse(t, fset, rel).Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					names[d.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.ValueSpec:
						for _, name := range s.Names {
							names[name.Name] = true
						}
					case *ast.TypeSpec:
						names[s.Name.Name] = true
						declared, ok := s.Type.(*ast.InterfaceType)
						if !ok {
							continue
						}
						methods := []string{}
						for _, field := range declared.Methods.List {
							for _, name := range field.Names {
								methods = append(methods, name.Name)
							}
						}
						sort.Strings(methods)
						interfaces[s.Name.Name] = methods
					}
				}
			}
		}
	}
	return names, interfaces
}

// Proves: ARCHITECTURE-16
func TestDriverContractIsSpecified(t *testing.T) {
	names, interfaces := engineNames(t)
	if len(interfaces) == 0 {
		t.Fatal("internal/engine declares no interface")
	}
	listed := map[string]bool{}
	for _, cells := range specTable(t, "#### Driver contract") {
		name := spans(cells[0])
		if len(name) != 1 || len(cells) < 2 {
			t.Fatalf("%s: a Driver contract row starts with one name in a code span, got %q", architectureSpec, cells)
		}
		listed[name[0]] = true
		if !names[name[0]] {
			t.Errorf("%s lists %s, which internal/engine does not declare", architectureSpec, name[0])
			continue
		}
		methods, declared := interfaces[name[0]]
		if !declared {
			continue
		}
		want := spans(cells[1])
		sort.Strings(want)
		if !slices.Equal(methods, want) {
			t.Errorf("%s lists the methods %v for %s, and internal/engine declares %v", architectureSpec, want, name[0], methods)
		}
	}
	for name := range interfaces {
		if !listed[name] {
			t.Errorf("internal/engine declares the interface %s, which the Driver contract of %s does not list", name, architectureSpec)
		}
	}
}
