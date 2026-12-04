package reconciliation

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

func gateTestBlocks(t *testing.T) ([]BlockDefinition, BlockDefinition) {
	t.Helper()
	machine := BlockDefinition{ID: "machine-a", Description: "remove the Machine", Stage: StageMachines, Kind: "Machine", Object: "a", Implementation: "machine-v1",
		ContentDigest: strings.Repeat("a", 64), Impacts: []string{"delete Machine/a"}, Request: json.RawMessage(`{}`)}
	service := BlockDefinition{ID: "service", Description: "remove the service", Stage: StageInfrastructureServices, Kind: "ArtifactServer", Object: "s", Implementation: "service-v1",
		ContentDigest: strings.Repeat("b", 64), Impacts: []string{"delete the service"}, Request: json.RawMessage(`{}`)}
	gate, err := StopGateDefinition("managed", []Block{{BlockDefinition: machine}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	machine.Dependencies, service.Dependencies = []string{"service"}, []string{gate.ID}
	return []BlockDefinition{machine, service}, gate
}

func refusedFor(err error, word string) bool {
	reported := diagnostics.Of(err)
	return len(reported) != 0 && strings.Contains(reported[0].Message, word)
}

func TestAnApplyPlanRefusesAStopGate(t *testing.T) {
	t.Parallel()
	blocks, gate := gateTestBlocks(t)
	if _, err := NewPlan(Destroy, append(blocks, gate)); err != nil {
		t.Fatalf("a removal with its stop gate = %v", err)
	}
	blocks[0].Dependencies, blocks[1].Dependencies = nil, nil
	if _, err := NewPlan(Apply, append(slices.Clone(blocks), gate)); !refusedFor(err, "removal it does not perform") {
		t.Fatalf("an apply plan with a stop gate = %v", err)
	}
	foreign := gate
	foreign.Request = json.RawMessage(`{"blocks":["service"],"machines":["a"]}`)
	blocks[0].Dependencies, blocks[1].Dependencies = []string{"service"}, []string{gate.ID}
	if _, err := NewPlan(Destroy, append(blocks, foreign)); !refusedFor(err, "gate") {
		t.Fatalf("a stop gate naming Machines its blocks do not realize = %v", err)
	}
	foreign.Request = json.RawMessage(`{"blocks":["missing"],"machines":["a"]}`)
	if _, err := NewPlan(Destroy, append(blocks, foreign)); err == nil {
		t.Fatal("a stop gate naming a block its plan lacks was accepted")
	}
}

func TestTheFoldOwnsNoGate(t *testing.T) {
	t.Parallel()
	blocks, gate := gateTestBlocks(t)
	machine, service := blocks[0], blocks[1]
	machine.Dependencies, service.Dependencies = nil, []string{"machine-a"}
	applied, err := NewPlan(Apply, []BlockDefinition{machine, service})
	if err != nil {
		t.Fatal(err)
	}
	removal, err := NewPlan(Destroy, append(blocks, gate))
	if err != nil {
		t.Fatal(err)
	}
	folded := Fold(
		Member{Operation: "apply", Plan: applied, States: map[string]BlockState{"machine-a": BlockDone, "service": BlockDone}},
		Member{Operation: "destroy", Plan: removal, States: map[string]BlockState{gate.ID: BlockDone, "service": BlockPending, "machine-a": BlockPending}},
	)
	for _, holding := range folded.Holdings() {
		if IsStopGate(holding.Block.BlockDefinition) {
			t.Fatalf("the fold holds the stop gate %s", holding.Block.ID)
		}
	}
	if _, held := folded.Holding(gate.ID); held {
		t.Fatal("the fold owns the done stop gate")
	}
}

func TestAStopGateStatesNothingItsMembersDoNotDerive(t *testing.T) {
	t.Parallel()
	blocks, gate := gateTestBlocks(t)
	for name, tamper := range map[string]func(*BlockDefinition){
		"description":    func(g *BlockDefinition) { g.Description = "stop nothing" },
		"impacts":        func(g *BlockDefinition) { g.Impacts = []string{"delete Machine/a"} },
		"no impacts":     func(g *BlockDefinition) { g.Impacts = nil },
		"exclusive key":  func(g *BlockDefinition) { g.Exclusive = []string{"pool"} },
		"throttle":       func(g *BlockDefinition) { g.Throttle = "bmc" },
		"cluster owners": func(g *BlockDefinition) { g.ClusterOwners = []string{"service"} },
		"groups": func(g *BlockDefinition) {
			g.Groups = []Group{{ID: "x", Description: "a group", Machines: []string{"a"}}}
		},
	} {
		tampered := gate
		tamper(&tampered)
		if _, err := NewPlan(Destroy, append(slices.Clone(blocks), tampered)); !refusedFor(err, "stop gate "+gate.ID+" ") {
			t.Errorf("a stop gate with another %s = %v", name, err)
		}
	}
}
