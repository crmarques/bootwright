package architecture_test

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestNoNextCommandIsBuiltOutsideTheMap keeps one builder of the command an
// incomplete operation names (OD48): the files that assemble a result, its
// terminal remedy, a resolution's remedy and an attempt's continuation name
// no preview of the apply as the next command; nextCommand in next.go names
// the continuation, under a selection that same selection.
func TestNoNextCommandIsBuiltOutsideTheMap(t *testing.T) {
	paths := []string{"attempts.go", "commands.go", "scheduler.go", "next.go"}
	seen := 0
	for _, source := range productionSources(t) {
		if source.owner != "internal/reconciliation/lifecycle" {
			continue
		}
		ast.Inspect(source.syntax, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			position := source.fileSet.Position(literal.Pos())
			if !slices.Contains(paths, filepath.Base(position.Filename)) {
				return true
			}
			seen++
			if strings.Contains(literal.Value, "apply --dry-run") {
				t.Errorf("%s: a next command names the apply preview; take it from nextCommand", position)
			}
			return true
		})
	}
	if seen == 0 {
		t.Fatal("no string literal of the next-command files was read")
	}
}
