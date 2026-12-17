package engine

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/plan"
)

type answerDriver struct{ state string }

func (d answerDriver) Observe(context.Context, plan.Step, Record) (Observation, error) {
	return Observation{State: d.state}, nil
}

func (d answerDriver) Act(context.Context, plan.Step, Record) error { return nil }

// Proves: PLAN-20, SAFETY-3
func TestObservationOutsideTheFiveAnswersBlocks(t *testing.T) {
	for _, state := range []string{"omitted", "unconfigured", "", "Present", "ok"} {
		e := operation()
		e.Drivers["a"] = answerDriver{state: state}
		d := e.Preview(t.Context(), true)[0]
		if d.Decision != "blocked" || d.Reason != "safety.unknown-state" || !strings.Contains(d.Note, "PLAN-20") {
			t.Errorf("answer %q was accepted: %+v", state, d)
		}
	}
	for _, state := range []string{"present", "absent", "partial", "foreign", "unknown"} {
		if !Answers(state) {
			t.Errorf("answer %q refused", state)
		}
	}
	e := operation()
	e.Drivers["a"] = answerDriver{state: "unknown"}
	if d := e.Preview(t.Context(), true)[0]; d.Decision != "blocked" || d.Reason != "safety.unknown-state" {
		t.Errorf("unknown must block: %+v", d)
	}
}

// Proves: PLAN-20
func TestNoDriverNamesAnAnswerOutsideTheFive(t *testing.T) {
	root := filepath.Join("..")
	fset := token.NewFileSet()
	checked := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			literal, ok := n.(*ast.CompositeLit)
			if !ok || !namesObservation(literal.Type) {
				return true
			}
			for _, element := range literal.Elts {
				pair, ok := element.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if key, ok := pair.Key.(*ast.Ident); !ok || key.Name != "State" {
					continue
				}
				checked++
				if value, ok := pair.Value.(*ast.BasicLit); ok {
					answer, err := strconv.Unquote(value.Value)
					if err != nil || !Answers(answer) {
						t.Errorf("%s answers %s", fset.Position(pair.Pos()), value.Value)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 50 {
		t.Fatalf("scanned only %d observation answers", checked)
	}
}

func namesObservation(expr ast.Expr) bool {
	switch typed := expr.(type) {
	case *ast.Ident:
		return typed.Name == "Observation"
	case *ast.SelectorExpr:
		return typed.Sel.Name == "Observation"
	}
	return false
}
