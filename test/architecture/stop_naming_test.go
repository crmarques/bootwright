package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const lifecycleStopsOwner = "internal/reconciliation/lifecycle"

// unnamedStops are the lifecycle stops no test or golden names: neither its
// code as a literal nor its variable inside the lifecycle package's tests. The
// set only shrinks: a stop a test names leaves it, and a new stop is named
// by a test when it is declared.
func unnamedStops() map[string]bool {
	return map[string]bool{
		"engine.records-read-only":           true,
		"engine.records-denied":              true,
		"engine.records-device":              true,
		"apply.nothing-declared":             true,
		"plan.input-uncompilable":            true,
		"plan.environment-invalid":           true,
		"apply.until-before-preparation":     true,
		"engine.resolved-unperformed":        true,
		"engine.resolved-partial":            true,
		"prepare.unsupported":                true,
		"engine.credential-cluster-unknown":  true,
		"engine.credential-external-cluster": true,
		"engine.credential-custody-unproved": true,
		"engine.produced-name-invalid":       true,
		"engine.sign-on-moved":               true,
	}
}

// TestEveryLifecycleStopIsNamedByATest holds each stop of the lifecycle
// package to a test that names its code, or to the ledger of those no test
// does.
func TestEveryLifecycleStopIsNamedByATest(t *testing.T) {
	declared := lifecycleStopNames(t, productionSources(t))
	if len(declared) < 100 {
		t.Fatalf("found %d lifecycle stops; the declaration shape has changed", len(declared))
	}
	names := namingTexts(t)
	named := map[string]bool{}
	for variable, code := range declared {
		if names.names(variable, code) {
			named[code] = true
		}
	}
	for _, problem := range namingProblems(declared, named, unnamedStops()) {
		t.Error(problem)
	}
}

func TestTheNamedStopLedgerOnlyShrinks(t *testing.T) {
	declared := map[string]string{"stopA": "a.one", "stopB": "a.two", "stopC": "a.three"}
	got := namingProblems(declared, map[string]bool{"a.two": true}, map[string]bool{"a.one": true, "a.two": true, "a.gone": true})
	want := []string{
		"a.gone is in unnamedStops and declares no lifecycle stop; remove it",
		"a.three is named by no test; name it in a test, or add it to unnamedStops only with the reason in the commit",
		"a.two is named by a test; remove it from unnamedStops",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("naming problems:\n%s", strings.Join(got, "\n"))
	}
}

func namingProblems(declared map[string]string, named, ledger map[string]bool) []string {
	codes := map[string]bool{}
	for _, code := range declared {
		codes[code] = true
	}
	var problems []string
	for _, code := range sortedKeys(codes) {
		switch {
		case !named[code] && !ledger[code]:
			problems = append(problems, code+" is named by no test; name it in a test, or add it to unnamedStops only with the reason in the commit")
		case named[code] && ledger[code]:
			problems = append(problems, code+" is named by a test; remove it from unnamedStops")
		}
	}
	for _, code := range sortedKeys(ledger) {
		if !codes[code] {
			problems = append(problems, code+" is in unnamedStops and declares no lifecycle stop; remove it")
		}
	}
	slices.Sort(problems)
	return problems
}

// lifecycleStopNames maps the variable of each lifecycle stop to its code.
func lifecycleStopNames(t *testing.T, sources []sourceFile) map[string]string {
	t.Helper()
	found := map[string]string{}
	for index := range sources {
		source := &sources[index]
		if source.owner != lifecycleStopsOwner {
			continue
		}
		for _, declaration := range source.syntax.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.VAR {
				continue
			}
			for _, spec := range general.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for position, name := range value.Names {
					literal, ok := value.Values[position].(*ast.CompositeLit)
					if !ok || !isStopType(source, literal.Type) {
						continue
					}
					for _, element := range literal.Elts {
						keyed, ok := element.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						if key, isIdent := keyed.Key.(*ast.Ident); isIdent && key.Name == "Code" {
							if code, isLiteral := keyed.Value.(*ast.BasicLit); isLiteral && code.Kind == token.STRING {
								found[name.Name], _ = strconv.Unquote(code.Value)
							}
						}
					}
				}
			}
		}
	}
	return found
}

// namingText is what the tests and goldens of the repository say: every
// string literal of a test file and every golden, and the identifiers of the
// lifecycle package's tests, which alone can name its unexported stops.
type namingText struct {
	text        string
	identifiers map[string]bool
}

func (a namingText) names(variable, code string) bool {
	if a.identifiers[variable] {
		return true
	}
	for from := 0; ; {
		at := strings.Index(a.text[from:], code)
		if at < 0 {
			return false
		}
		start, end := from+at, from+at+len(code)
		if !codeRune(a.text, start-1) && !codeContinues(a.text, end) {
			return true
		}
		from = start + 1
	}
}

func codeContinues(text string, end int) bool {
	if end < len(text) && text[end] == '.' {
		return codeRune(text, end+1) && text[end+1] != '.'
	}
	return codeRune(text, end)
}

func codeRune(text string, at int) bool {
	if at < 0 || at >= len(text) {
		return false
	}
	character := text[at]
	return character == '.' || character == '-' || character == '_' || character >= '0' && character <= '9' ||
		character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z'
}

func namingTexts(t *testing.T) namingText {
	t.Helper()
	root := filepath.Join("..", "..")
	var text strings.Builder
	identifiers := map[string]bool{}
	fileSet := token.NewFileSet()
	for _, directory := range []string{"api", "internal", "cmd", "ansible"} {
		err := walkSource(root, directory, func(file string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			relative, err := filepath.Rel(root, file)
			if err != nil {
				return err
			}
			relative = filepath.ToSlash(relative)
			switch {
			case strings.HasSuffix(relative, "_test.go"):
				if relative == lifecycleStopsOwner+"/stops_test.go" {
					return nil
				}
				return collectTestNames(fileSet, file, strings.HasPrefix(relative, lifecycleStopsOwner+"/"), &text, identifiers)
			case strings.Contains(relative, "/testdata/") || strings.Contains(relative, "/goldens/"):
				data, err := os.ReadFile(file)
				if err != nil {
					return err
				}
				text.Write(data)
				text.WriteByte('\n')
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return namingText{text: text.String(), identifiers: identifiers}
}

func collectTestNames(fileSet *token.FileSet, file string, lifecycle bool, text *strings.Builder, identifiers map[string]bool) error {
	syntax, err := parser.ParseFile(fileSet, file, nil, 0)
	if err != nil {
		return err
	}
	ast.Inspect(syntax, func(node ast.Node) bool {
		switch typed := node.(type) {
		case *ast.BasicLit:
			if typed.Kind == token.STRING {
				if value, err := strconv.Unquote(typed.Value); err == nil {
					text.WriteString(value)
					text.WriteByte('\n')
				}
			}
		case *ast.Ident:
			if lifecycle {
				identifiers[typed.Name] = true
			}
		}
		return true
	})
	return nil
}
