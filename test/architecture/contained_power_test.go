package architecture_test

import (
	"go/ast"
	"testing"
)

// TestTheKubeVirtCapabilityDrivesNoMachinePower keeps the start of a hosted
// Machine's host nodes with the engine (B1622): the KubeVirt capability reads
// and changes its VirtualMachines, and never calls Execution.PowerMachine.
func TestTheKubeVirtCapabilityDrivesNoMachinePower(t *testing.T) {
	read := false
	for _, source := range productionSources(t) {
		if source.owner != "internal/substrate/kubevirt" {
			continue
		}
		read = true
		ast.Inspect(source.syntax, func(node ast.Node) bool {
			if selector, ok := node.(*ast.SelectorExpr); ok && selector.Sel.Name == "PowerMachine" {
				t.Errorf("%s: %s calls PowerMachine; the engine starts a hosted Machine's host nodes", source.path, source.fileSet.Position(selector.Pos()))
			}
			return true
		})
	}
	if !read {
		t.Fatal("no source of internal/substrate/kubevirt was read")
	}
}
