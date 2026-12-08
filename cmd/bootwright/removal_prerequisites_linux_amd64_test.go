//go:build linux && amd64

package main

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func unmetRemovalPrerequisites(t *testing.T, state *compilation.State, name string) ([]lifecycle.Unremovable, int) {
	t.Helper()
	checked := 0
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	var unmet []lifecycle.Unremovable
	for _, definition := range productionDefinitions(t, state, name) {
		capability, _ := resolver.Resolve(definition.Kind, definition.Implementation)
		source, checks := capability.(lifecycle.RemovalPrerequisites)
		if !checks {
			continue
		}
		checked++
		rows, err := source.RemovalPrerequisites(reconciliation.Block{BlockDefinition: definition})
		if err != nil {
			t.Fatalf("%s: block %s: %v", name, definition.ID, err)
		}
		unmet = append(unmet, rows...)
	}
	return unmet, checked
}

func TestEveryExampleMeetsTheRemovalPrerequisitesOfWhatItBuilds(t *testing.T) {
	t.Parallel()
	checked := 0
	for name := range exampleDirectories(t) {
		if name == refusedExample {
			continue
		}
		state, _ := compileAcceptance(t, exampleDirectory(t, name))
		unmet, blocks := unmetRemovalPrerequisites(t, state, name)
		if len(unmet) != 0 {
			t.Errorf("%s: a fresh apply would refuse %+v", name, unmet)
		}
		checked += blocks
	}
	if checked == 0 {
		t.Fatal("no example plans a block with a removal prerequisite")
	}
}

func TestAPhysicalCephDiskWithNoErasePolicyIsAnUnmetRemovalPrerequisite(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, editedExample(t, "physical-3-nodes-ceph", exampleEdit{"infra/machines/metal-01.yaml",
		"        onInstall: metadataClear\n        onRemoval: metadataClear\n", "        onInstall: metadataClear\n"}))
	unmet, blocks := unmetRemovalPrerequisites(t, state, "physical-3-nodes-ceph")
	if blocks != 4 {
		t.Fatalf("checked %d blocks, want the cluster's retirement and the three Machines' erases", blocks)
	}
	if len(unmet) != 1 || unmet[0].Kind != "Machine" || unmet[0].Object != "metal-01" || unmet[0].Field != "spec.hardware.dataDisks" ||
		!strings.Contains(unmet[0].Reason, "/dev/disk/by-id/wwn-0x5000000000000001") || !strings.Contains(unmet[0].Remedy, "onRemoval") {
		t.Fatalf("unmet = %+v", unmet)
	}
}
