package architecture_test

import (
	"go/ast"
	"slices"
	"testing"
)

// TestNoResolutionReadsRetiresOffline keeps a fresh destroy's resolution one
// rule for every block (D123, WP7.16): a capability's offline retirement is
// read only where its block facts and kept modes are derived, never to skip
// the apply observation.
func TestNoResolutionReadsRetiresOffline(t *testing.T) {
	readers := []string{
		"internal/reconciliation/lifecycle/block_facts.go",
		"internal/reconciliation/lifecycle/kept_modes.go",
	}
	for _, source := range productionSources(t) {
		if slices.Contains(readers, source.path) {
			continue
		}
		ast.Inspect(source.syntax, func(node ast.Node) bool {
			if found, ok := node.(*ast.SelectorExpr); ok && found.Sel.Name == "RetiresOffline" {
				t.Errorf("%s: reads RetiresOffline outside the block facts and kept modes", source.fileSet.Position(found.Pos()))
			}
			return true
		})
	}
}
