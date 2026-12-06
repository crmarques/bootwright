//go:build linux && amd64

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const modulePath = "github.com/crmarques/bootwright/"

// preparationPublishers names, per package directory and receiver type, the
// methods that publish an attempt's preparation: a call of an Execution's
// Prepare or PrepareRemoval, or an Invocation that sets Preparation or
// RemovalPreparation for the runner.
func preparationPublishers(t *testing.T, directory string) map[string][]string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	publishers := map[string][]string{}
	fileSet := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		syntax, err := parser.ParseFile(fileSet, filepath.Join(directory, entry.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, declaration := range syntax.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Recv == nil || function.Body == nil {
				continue
			}
			receiver := receiverName(function.Recv.List[0].Type)
			ast.Inspect(function.Body, func(node ast.Node) bool {
				if publishes(node) {
					publishers[receiver] = append(publishers[receiver], function.Name.Name)
				}
				return true
			})
		}
	}
	return publishers
}

func receiverName(expression ast.Expr) string {
	switch typed := expression.(type) {
	case *ast.StarExpr:
		return receiverName(typed.X)
	case *ast.Ident:
		return typed.Name
	}
	return ""
}

func publishes(node ast.Node) bool {
	switch typed := node.(type) {
	case *ast.CallExpr:
		selector, ok := typed.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		owner, ok := selector.X.(*ast.Ident)
		return selector.Sel.Name == "PrepareRemoval" || selector.Sel.Name == "Prepare" && ok && (owner.Name == "e" || owner.Name == "execution")
	case *ast.CompositeLit:
		kind, ok := typed.Type.(*ast.SelectorExpr)
		if !ok || kind.Sel.Name != "Invocation" {
			return false
		}
		for _, element := range typed.Elts {
			if pair, ok := element.(*ast.KeyValueExpr); ok {
				if key, ok := pair.Key.(*ast.Ident); ok && (key.Name == "Preparation" || key.Name == "RemovalPreparation") {
					return true
				}
			}
		}
	}
	return false
}

// TestEveryPreparationPublisherDeclaresIt keeps the preparation rule declared
// (specs/state-reconciliation.md#operation-records): a binding whose
// capability publishes a preparation states why in its contract, with an
// existing spec section, and one that publishes none states nothing.
func TestEveryPreparationPublisherDeclaresIt(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, controllerDependencies{}, nil)
	scanned := map[string]map[string][]string{}
	declared := 0
	for _, binding := range resolver.Bindings() {
		capability, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		bound := reflect.TypeOf(capability)
		for bound.Kind() == reflect.Pointer {
			bound = bound.Elem()
		}
		directory, inModule := strings.CutPrefix(bound.PkgPath(), modulePath)
		if !inModule {
			t.Fatalf("%s/%s is bound to %s outside the module", binding.Kind, binding.Implementation, bound)
		}
		if scanned[directory] == nil {
			scanned[directory] = preparationPublishers(t, filepath.Join("..", "..", directory))
		}
		methods := scanned[directory][bound.Name()]
		reason := capability.Contract().Preparation
		switch {
		case len(methods) != 0 && reason == "":
			t.Errorf("%s/%s publishes a preparation in %v but its contract states no reason", binding.Kind, binding.Implementation, methods)
		case len(methods) == 0 && reason != "":
			t.Errorf("%s/%s states a preparation reason but publishes none", binding.Kind, binding.Implementation)
		case reason != "" && !specAnchorExists(t, reason):
			t.Errorf("%s/%s names no existing spec section for its preparation: %q", binding.Kind, binding.Implementation, reason)
		}
		if reason != "" {
			declared++
		}
	}
	if declared == 0 {
		t.Fatal("no binding declares a preparation")
	}
}
