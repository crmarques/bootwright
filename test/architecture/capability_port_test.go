package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// portVocabulary reads the exported type names and the imports of the
// non-test Go files of one package directory.
func portVocabulary(t *testing.T, directory string) (types, imports []string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", directory, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, imported := range file.Imports {
			value, _ := strconv.Unquote(imported.Path.Value)
			imports = append(imports, value)
		}
		for _, declaration := range file.Decls {
			general, isGeneral := declaration.(*ast.GenDecl)
			if !isGeneral || general.Tok != token.TYPE {
				continue
			}
			for _, spec := range general.Specs {
				if name := spec.(*ast.TypeSpec).Name.Name; ast.IsExported(name) {
					types = append(types, name)
				}
			}
		}
	}
	return types, imports
}

// redeclared names the capability port's types another package declares again.
func redeclared(port, other []string) []string {
	var found []string
	for _, name := range port {
		if slices.Contains(other, name) {
			found = append(found, name)
		}
	}
	return found
}

// TestTheCapabilityPortHoldsItsVocabularyAlone holds the capability port
// package (specs/architecture.md#capability-port-vocabulary) to the core it
// may import, and fails when the lifecycle engine declares one of its types
// again, so a domain reads the new vocabulary from the port, never from the
// engine.
func TestTheCapabilityPortHoldsItsVocabularyAlone(t *testing.T) {
	t.Parallel()
	const module = "github.com/crmarques/bootwright/"
	port, imports := portVocabulary(t, "internal/reconciliation/capability")
	for _, imported := range imports {
		if strings.HasPrefix(imported, module) && imported != module+"internal/reconciliation" && imported != module+"api/v1alpha1" {
			t.Errorf("the capability port imports %s; it may import only the core reconciliation package and the API", imported)
		}
	}
	if !slices.Contains(port, "Contract") || !slices.Contains(port, "HostUse") {
		t.Fatalf("the capability port declares %v", port)
	}
	engine, _ := portVocabulary(t, "internal/reconciliation/lifecycle")
	if found := redeclared(port, engine); len(found) != 0 {
		t.Errorf("the lifecycle engine declares the port's types %v again", found)
	}
	if found := redeclared(port, append(slices.Clone(engine), "Contract")); !slices.Equal(found, []string{"Contract"}) {
		t.Errorf("a planted engine Contract type is reported as %v", found)
	}
}
