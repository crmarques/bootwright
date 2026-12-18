package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/providers"
)

// machine discover reports an inventory only when its observation read the
// disks; an empty result, a dry run and a step that did not run are refusals
// that name the command continuing the work.
//
// Proves: MACHINES-58, OUTPUT-31.
func TestDiscoverPrintsOnlyAProvedInventory(t *testing.T) {
	c := &command{options: options{context: "trial", name: "node"}}
	booted := []string{"node"}
	waiting := providers.Inventory{Machine: "node", Source: providers.LinuxBootRequired}
	proved := providers.Inventory{Machine: "node", Source: "linux"}
	if err := c.bootedInventory("node", booted, "op-1", false, proved, nil); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		dry    bool
		result providers.Inventory
		text   string
		next   string
	}{
		{false, providers.Inventory{}, "did not run in this operation", "bootwright operation resume --context trial --id op-1"},
		{false, waiting, "did not run in this operation", "bootwright operation resume --context trial --id op-1"},
		{true, waiting, "the dry run reads no disks", "bootwright machine discover --context trial --name node"},
		{true, providers.Inventory{}, "the dry run reads no disks", "bootwright machine discover --context trial --name node"},
	} {
		c.dry = tt.dry
		err := c.bootedInventory("node", booted, "op-1", false, tt.result, nil)
		var hinted interface{ Next() string }
		if err == nil || !strings.Contains(err.Error(), tt.text) || !errors.As(err, &hinted) || hinted.Next() != tt.next {
			t.Fatal("an unproved inventory must not print as success", tt.dry, err)
		}
	}
}

// A failed prerequisite of the discover plan reaches the operator first; a
// failed inventory step is reported only once, for its Machine.
//
// Proves: MACHINES-58, OUTPUT-33.
func TestDiscoverKeepsAFailedPrerequisite(t *testing.T) {
	c := &command{options: options{context: "trial"}}
	c.hints.events = "bootwright logs --context trial --operation op-1"
	machines := diagnosticBatch{{Code: "machines.discovery-unavailable", Message: "Machine/node — waits"}}
	server := &engine.CheckProgress{Step: "ArtifactServer/a", Target: "ArtifactServer/a", Code: "apply.pending-object", Check: "native identity and readiness", Last: "no verified completion",
		Next: "bootwright operation resume --context trial --id op-1", Cause: "the listener could not bind its port"}
	var batch diagnosticBatch
	if err := c.withApplied(machines, server, []string{"node"}); !errors.As(err, &batch) || len(batch) != 2 || batch[0].Code != "apply.pending-object" ||
		batch[0].Next != c.hints.events || !strings.Contains(batch[0].Message, "could not bind") {
		t.Fatalf("lost the prerequisite failure %#v", batch)
	}
	inventory := &engine.CheckProgress{Step: "Machine/node/inventory", Code: "apply.pending-object"}
	if err := c.withApplied(machines, inventory, []string{"node"}); !errors.As(err, &batch) || len(batch) != 1 {
		t.Fatal("reported the inventory step twice", err)
	}
	if err := c.withApplied(nil, server, []string{"node"}); !errors.Is(err, server) {
		t.Fatal("lost the prerequisite failure without a Machine failure", err)
	}
}
