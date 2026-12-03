package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const automationFormatsSource = "cmd/bootwright/contract_versions_test.go"

// TestEveryGoReadAutomationFormatIsKeyedByItsGoConstant holds the entries of
// the automation format classification that Go reads, a mirrored version and
// a persisted literal Go also declares, to the Go constant as key. The key
// then moves with the constant, so a change made only on the Go side leaves the
// plugin's literal unclassified and fails make quick. A format only the
// automation reads keeps its string key under its contract golden.
func TestEveryGoReadAutomationFormatIsKeyedByItsGoConstant(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", automationFormatsSource))
	if err != nil {
		t.Fatal(err)
	}
	sources := productionSources(t)
	problems, entries := goReadKeyProblems(t, data, goStringConstants(t, sources), goStringConstantNames(t, sources))
	if entries < 100 {
		t.Fatalf("read %d classified literals; the classification's shape has changed", entries)
	}
	for _, problem := range problems {
		t.Error(problem)
	}
}

func TestAStringKeyOnAGoReadAutomationFormatIsRefused(t *testing.T) {
	source := []byte(`package main

func formats() {
	host := persistedBy("h")
	_ = map[string]automationFormat{
		"machine-x-v1":        {class: formatMirrored},
		pkg.Version:           {class: formatMirrored},
		"ceph-only-v1":        host,
		"go-decoded-v1":       persistedBy("h"),
		"ansible-only-v1":     persistedBy("h"),
		"transient-name":      transient("why"),
		"go-declared-fixed-v1": fixedBy(kindPlace, "why", "h"),
		localVersion:          {class: formatMirrored},
		pkg.Prefix + "-v1":    {class: formatMirrored},
		pkg.Absent:            persistedBy("h"),
	}
}
`)
	constants := map[string]string{"machine-x-v1": "x.Version", "go-decoded-v1": "y.Decoded", "go-declared-fixed-v1": "z.Fixed", "pkg-v1": "pkg.Version"}
	got, entries := goReadKeyProblems(t, source, constants, map[string]bool{"x.Version": true, "y.Decoded": true, "z.Fixed": true, "pkg.Version": true})
	want := []string{
		`"go-decoded-v1" is a persisted literal Go declares as y.Decoded; key it by that constant`,
		`"machine-x-v1" is a mirrored literal keyed by a string; key it by the Go constant x.Version`,
		`a mirrored literal is keyed by localVersion, which is no constant a production package declares; key it by a selector of one`,
		`a mirrored literal is keyed by pkg.Prefix + "-v1", which is no constant a production package declares; key it by a selector of one`,
		`a persisted literal is keyed by pkg.Absent, which is no constant a production package declares; key it by a selector of one`,
	}
	if entries != 10 || !slices.Equal(got, want) {
		t.Fatalf("entries %d, problems %q, want %q", entries, got, want)
	}
}

func goReadKeyProblems(t *testing.T, source []byte, constants map[string]string, declared map[string]bool) ([]string, int) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "formats.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	persisted := map[string]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok || len(assign.Rhs) != 1 {
			return true
		}
		if call, ok := assign.Rhs[0].(*ast.CallExpr); ok && calledAs(call, "persistedBy") {
			for _, left := range assign.Lhs {
				if name, ok := left.(*ast.Ident); ok {
					persisted[name.Name] = true
				}
			}
		}
		return true
	})
	var problems []string
	entries := 0
	ast.Inspect(file, func(node ast.Node) bool {
		literal, ok := node.(*ast.CompositeLit)
		if !ok || !isAutomationFormatMap(literal.Type) {
			return true
		}
		for _, element := range literal.Elts {
			entry, ok := element.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			entries++
			key, isString := entry.Key.(*ast.BasicLit)
			if !isString || key.Kind != token.STRING {
				if class := formatClass(entry.Value, persisted); class != "" && !isProductionConstant(entry.Key, declared) {
					problems = append(problems, "a "+class+" literal is keyed by "+exprText(entry.Key)+", which is no constant a production package declares; key it by a selector of one")
				}
				continue
			}
			value, _ := strconv.Unquote(key.Value)
			switch formatClass(entry.Value, persisted) {
			case "mirrored":
				name := constants[value]
				if name == "" {
					name = "that declares it"
				}
				problems = append(problems, strconv.Quote(value)+" is a mirrored literal keyed by a string; key it by the Go constant "+name)
			case "persisted":
				if name, declared := constants[value]; declared {
					problems = append(problems, strconv.Quote(value)+" is a persisted literal Go declares as "+name+"; key it by that constant")
				}
			}
		}
		return true
	})
	sort.Strings(problems)
	return problems, entries
}

// isProductionConstant is whether key is pkg.Name for a string constant of a
// production package, not a test-local constant or an expression over them.
func isProductionConstant(key ast.Expr, declared map[string]bool) bool {
	selector, ok := key.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := selector.X.(*ast.Ident)
	return ok && declared[pkg.Name+"."+selector.Sel.Name]
}

func exprText(expression ast.Expr) string {
	var text strings.Builder
	if err := printer.Fprint(&text, token.NewFileSet(), expression); err != nil {
		return "an expression"
	}
	return text.String()
}

func isAutomationFormatMap(expression ast.Expr) bool {
	mapType, ok := expression.(*ast.MapType)
	if !ok {
		return false
	}
	value, ok := mapType.Value.(*ast.Ident)
	return ok && value.Name == "automationFormat"
}

func calledAs(call *ast.CallExpr, name string) bool {
	function, ok := call.Fun.(*ast.Ident)
	return ok && function.Name == name
}

func formatClass(value ast.Expr, persisted map[string]bool) string {
	switch typed := value.(type) {
	case *ast.CompositeLit:
		for _, element := range typed.Elts {
			if keyed, ok := element.(*ast.KeyValueExpr); ok {
				key, _ := keyed.Key.(*ast.Ident)
				class, _ := keyed.Value.(*ast.Ident)
				switch {
				case key == nil || key.Name != "class" || class == nil:
				case class.Name == "formatMirrored":
					return "mirrored"
				case class.Name == "formatPersisted":
					return "persisted"
				}
			}
		}
	case *ast.CallExpr:
		if calledAs(typed, "persistedBy") {
			return "persisted"
		}
	case *ast.Ident:
		if persisted[typed.Name] {
			return "persisted"
		}
	}
	return ""
}

// goStringConstants maps the value of each string constant production Go
// declares to the package-qualified name of its first declaration.
func goStringConstants(t *testing.T, sources []sourceFile) map[string]string {
	t.Helper()
	found := map[string]string{}
	for index := range sources {
		source := &sources[index]
		for _, declaration := range source.syntax.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST {
				continue
			}
			for _, spec := range general.Specs {
				value := spec.(*ast.ValueSpec)
				for position, name := range value.Names {
					if position >= len(value.Values) {
						continue
					}
					if literal, ok := value.Values[position].(*ast.BasicLit); ok && literal.Kind == token.STRING {
						text, _ := strconv.Unquote(literal.Value)
						if _, seen := found[text]; !seen {
							found[text] = source.syntax.Name.Name + "." + name.Name
						}
					}
				}
			}
		}
	}
	return found
}

// goStringConstantNames is the package-qualified name of every string
// constant production Go declares, including those whose value another
// declaration repeats.
func goStringConstantNames(t *testing.T, sources []sourceFile) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	for index := range sources {
		source := &sources[index]
		for _, declaration := range source.syntax.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST {
				continue
			}
			for _, spec := range general.Specs {
				value := spec.(*ast.ValueSpec)
				for position, name := range value.Names {
					if position < len(value.Values) {
						if literal, ok := value.Values[position].(*ast.BasicLit); ok && literal.Kind == token.STRING {
							found[source.syntax.Name.Name+"."+name.Name] = true
						}
					}
				}
			}
		}
	}
	return found
}
