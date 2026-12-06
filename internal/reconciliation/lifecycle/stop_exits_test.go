package lifecycle

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Every engine stop declares at least one typed exit, its recovery is the
// projection of its first exit, and a stop that leaves nothing changed and
// names repeating unchanged as its only exit is one whose cause moves by
// itself, so no exit set returns to the same stop.
func TestEveryStopExitIsAdmitted(t *testing.T) {
	selfMoving := []diagnostics.Cause{diagnostics.CauseConcurrency, diagnostics.CauseInterrupt, diagnostics.CauseDeadline,
		diagnostics.CauseEnvironment, diagnostics.CauseTarget}
	for _, stop := range Stops() {
		if len(stop.Exits) == 0 {
			t.Errorf("stop %s declares no exit", stop.Code)
			continue
		}
		if stop.Recovered() != stop.Recovery {
			t.Errorf("stop %s declares recovery %s, and its first exit %s projects %s", stop.Code, stop.Recovery, stop.Exits[0].Kind, stop.Recovered())
		}
		for _, exit := range stop.Exits {
			if !slices.Contains(diagnostics.ExitKinds(), exit.Kind) || (exit.Kind == diagnostics.ExitRun) != (exit.Verb != "") {
				t.Errorf("stop %s declares the exit %+v", stop.Code, exit)
			}
		}
		onlyRepeat := !slices.ContainsFunc(stop.Exits, func(exit diagnostics.Exit) bool { return exit.Kind != diagnostics.ExitRepeat })
		if onlyRepeat && stop.Certainty == diagnostics.CertaintyNone && !slices.Contains(selfMoving, stop.Cause) {
			t.Errorf("stop %s changes nothing, its cause %s does not move by itself, and its only exit repeats the same command", stop.Code, stop.Cause)
		}
	}
}

// A raise site replaces its stop's declared remedy only when the stop is a
// variable row and the site's remedy differs from the row's; a site that would
// repeat the row passes none. Every variable row has a raise site that fills
// it with another remedy.
func TestOnlyAVariableStopTakesARaiseSiteRemedy(t *testing.T) {
	declared := map[string]diagnostics.Stop{}
	names := map[string]string{}
	files := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var parsed []*ast.File
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(files, filepath.Join(".", entry.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, file)
	}
	for _, stop := range Stops() {
		declared[stop.Code] = stop
	}
	for _, file := range parsed {
		ast.Inspect(file, func(node ast.Node) bool {
			spec, ok := node.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for index, value := range spec.Values {
				literal, ok := value.(*ast.CompositeLit)
				if !ok || len(spec.Names) <= index {
					continue
				}
				for _, element := range literal.Elts {
					field, ok := element.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					if key, isIdent := field.Key.(*ast.Ident); isIdent && key.Name == "Code" {
						if code, isLiteral := field.Value.(*ast.BasicLit); isLiteral {
							names[spec.Names[index].Name] = strings.Trim(code.Value, `"`)
						}
					}
				}
			}
			return true
		})
	}
	filled := map[string]bool{}
	for _, file := range parsed {
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (selector.Sel.Name != "Fail" || len(call.Args) != 2) && (selector.Sel.Name != "FailWith" || len(call.Args) != 3) {
				return true
			}
			receiver, ok := selector.X.(*ast.Ident)
			if !ok || names[receiver.Name] == "" {
				return true
			}
			if remedy, isLiteral := call.Args[1].(*ast.BasicLit); isLiteral {
				value, err := strconv.Unquote(remedy.Value)
				if err != nil || value == "" {
					return true
				}
				if value == declared[names[receiver.Name]].Remedy {
					t.Errorf("%s passes %s its own catalog remedy; pass none", files.Position(call.Pos()), names[receiver.Name])
					return true
				}
			}
			filled[names[receiver.Name]] = true
			if !declared[names[receiver.Name]].Variable {
				t.Errorf("%s replaces the remedy of %s, which is no variable row", files.Position(call.Pos()), names[receiver.Name])
			}
			return true
		})
	}
	for _, code := range slices.Sorted(maps.Keys(declared)) {
		if declared[code].Variable && !filled[code] {
			t.Errorf("stop %s is a variable row that no raise site fills", code)
		}
	}
}
