package providers

import (
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: MACHINES-58, OUTPUT-33.
func TestAStoppedInventoryNamesItsPhaseFirst(t *testing.T) {
	j := &InventoryBoot{active: workspace.Context{Name: "trial"}, control: &Control{step: plan.Step{ID: "Machine/node"}},
		binding: inventoryBinding{Machine: "node", Server: api.ServerReference{ServerRef: "artifact-server"}}}
	stop := func(message string) error {
		return j.stopped(&runner.PlayError{Ending: protocol.FailedExit, Exit: "exit status 2",
			Stop: &protocol.Stop{Task: "Stop at an unproved disk discovery operation", Role: "bootwright.core.managedos_disk_discovery", Host: "localhost", Kind: "failed", Message: message}})
	}
	for _, tt := range []struct{ phase, next string }{
		{"media-delivery", "bootwright apply --context trial --kind ArtifactServer --name artifact-server"},
		{"publication", "bootwright apply --context trial --kind ArtifactServer --name artifact-server"},
		{"ssh", "bootwright controller check --context trial"},
		{"media-insertion", "bootwright machine bmc info --context trial --name node"},
		{"power-on", "bootwright machine bmc info --context trial --name node"},
		{"inventory", "bootwright get --context trial --kind Machine --name node -o yaml"},
	} {
		message := "disk discovery stopped during a phase (phase " + tt.phase + "): the listener returned HTTP 403"
		err := stop(message)
		var stopped *InventoryStop
		if !errors.As(err, &stopped) || stopped.Next() != tt.next || err.Error() != "machines.discovery-unavailable: RAM inventory stopped: "+message {
			t.Fatal(tt.phase, err, stopped.Next())
		}
		if cause := stopped.ActionCause(); !strings.Contains(cause, "task: Stop at an unproved disk discovery operation") || !strings.HasSuffix(cause, message) {
			t.Fatal(cause)
		}
	}
	err := j.stopped(&runner.PlayError{Ending: protocol.FailedExit, Stop: &protocol.Stop{Task: "Reach", Host: "localhost", Kind: "failed"}})
	var stopped *InventoryStop
	if !errors.As(err, &stopped) || stopped.Next() != "bootwright logs --context trial --raw --step Machine/node" || !strings.Contains(err.Error(), "task: Reach failed on host localhost") {
		t.Fatal(err)
	}
}
