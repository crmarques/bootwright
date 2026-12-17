package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/specs"
)

var codeShape = regexp.MustCompile(`^[a-z][a-z0-9-]*\.[a-z][a-z0-9-]*$`)

// Proves: ARCHITECTURE-11, OUTPUT-22, OUTPUT-23
// A refusal code travels as a wrapped value, never as error text alone, and
// no code is read back from error text. An engine Reason and a compatibility
// finding spell codes as text, so each must name a registered diagnostic.
// specs/emitted_codes_test.go registers the codes of other literals.
func TestCodesTravelInTheChain(t *testing.T) {
	refusals := refusalCodes(t)
	registered := func(code string) bool {
		row, err := specs.Explain(code)
		return err == nil && row.Code != ""
	}
	for _, root := range []string{"internal", "addons", "cmd"} {
		err := filepath.WalkDir(filepath.Join("../..", root), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "/testdata/") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel("../..", path)
			engine := strings.HasPrefix(rel, "internal/engine/")
			compatibility := rel == "internal/providers/compatibility.go"
			ast.Inspect(file, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					name := callName(n.Fun)
					if (name == "errors.New" || name == "fmt.Errorf") && len(n.Args) > 0 {
						if text, ok := leading(n.Args[0]); ok && refusals[prefix(text)] {
							t.Errorf("%s: %s(%q) spells a refusal code; use the diagnostics value", rel, name, text)
						}
					}
					if name == "strings.HasPrefix" && len(n.Args) == 2 {
						if inner, ok := n.Args[0].(*ast.CallExpr); ok && callName(inner.Fun) == "Error" {
							if text, ok := leading(n.Args[1]); ok && codeShape.MatchString(prefix(text)) {
								t.Errorf("%s: reads code %q back from error text", rel, text)
							}
						}
					}
					if compatibility && name == "fail" && len(n.Args) == 3 {
						if text, ok := leading(n.Args[2]); ok && strings.Contains(text, ":") && codeShape.MatchString(prefix(text)) && !registered(prefix(text)) {
							t.Errorf("%s: finding %q names an unregistered code", rel, text)
						}
					}
				case *ast.AssignStmt:
					if !engine {
						return true
					}
					for i, lhs := range n.Lhs {
						if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "Reason" && i < len(n.Rhs) {
							reason(t, rel, n.Rhs[i], registered)
						}
					}
				case *ast.KeyValueExpr:
					if key, ok := n.Key.(*ast.Ident); ok && engine && key.Name == "Reason" {
						reason(t, rel, n.Value, registered)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Proves: PROVIDERS-56
// An adapter warning reaches the operator as a note, so its code needs the
// diagnostic row of the area that owns it.
func TestWarningCodesAreRegisteredNotes(t *testing.T) {
	for _, code := range adapterprotocol.WarningCodes() {
		row, err := specs.Explain(code)
		if err != nil || row.Code != code || row.Class != "note" {
			t.Errorf("warning code %s has no note row in the specifications: %v", code, err)
		}
	}
}

func reason(t *testing.T, file string, expr ast.Expr, registered func(string) bool) {
	t.Helper()
	if text, ok := leading(expr); ok && codeShape.MatchString(text) && !registered(text) {
		t.Errorf("%s: Reason %q names an unregistered code", file, text)
	}
}

func refusalCodes(t *testing.T) map[string]bool {
	file, err := parser.ParseFile(token.NewFileSet(), "../diagnostics/refusal.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok {
			if typ, ok := spec.Type.(*ast.Ident); ok && typ.Name == "refusal" {
				for _, value := range spec.Values {
					if text, ok := leading(value); ok {
						codes[text] = true
					}
				}
			}
		}
		return true
	})
	if len(codes) == 0 {
		t.Fatal("no refusal codes found")
	}
	return codes
}

func callName(fun ast.Expr) string {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		if pkg, ok := f.X.(*ast.Ident); ok && (pkg.Name == "errors" || pkg.Name == "fmt" || pkg.Name == "strings") {
			return pkg.Name + "." + f.Sel.Name
		}
		return f.Sel.Name
	}
	return ""
}

// The literal at the start of a string expression, through concatenation.
func leading(expr ast.Expr) (string, bool) {
	for {
		switch e := expr.(type) {
		case *ast.BinaryExpr:
			if e.Op != token.ADD {
				return "", false
			}
			expr = e.X
		case *ast.BasicLit:
			if e.Kind != token.STRING {
				return "", false
			}
			text, err := strconv.Unquote(e.Value)
			return text, err == nil
		default:
			return "", false
		}
	}
}

func prefix(text string) string {
	code, _, _ := strings.Cut(text, ":")
	return code
}
