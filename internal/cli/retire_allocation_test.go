package cli

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: MACHINES-68, MACHINES-S25
func TestDestroyGroupsAllocationUnderInstall(t *testing.T) {
	c := &command{App: App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}}, path: "destroy", options: options{kind: "Machine", name: "guest"}}
	b := &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}, Dependencies: &api.Dependencies{Runs: map[string]api.Run{}}}
	done := func(object, action string, needs ...string) engine.Record {
		return engine.Record{Object: object, Action: action, Needs: needs, Creator: "apply", Identity: object + "/" + action, Request: action, Outcome: "done"}
	}
	state := &engine.State{Records: map[string]engine.Record{
		"MachineProvider/host":   done("MachineProvider/host", "provision"),
		"Machine/guest/allocate": done("Machine/guest", "allocate", "MachineProvider/host", "Network/lan"),
		"Machine/guest":          done("Machine/guest", "provision", "Machine/guest/allocate", "MachineProvider/host"),
	}}
	p, err := c.retirementSelection(b, state)
	if err != nil || len(p.Steps) != 1 {
		t.Fatal(p, err)
	}
	s := p.Steps[0]
	if s.ID != "Machine/guest" || s.Action != "destroy" || !slices.Equal(s.RetireWith, []string{"Machine/guest/allocate"}) {
		t.Fatal("allocation not retired with its install", s)
	}
	if slices.Contains(s.Needs, "Machine/guest/allocate") || !slices.Contains(s.Needs, "MachineProvider/host") || !slices.Contains(s.Needs, "Network/lan") {
		t.Fatal("grouped step lost or kept the wrong prerequisites", s.Needs)
	}
	delete(state.Records, "Machine/guest")
	if _, err = c.retirementSelection(b, state); err == nil || !strings.HasPrefix(err.Error(), "destroy.in-use") {
		t.Fatal("a lone allocation was removed independently", err)
	}
}
