package lifecycle

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func TestMachineProgressUsesOnlyHostFactsItCanDecodeFromTheRecordedContract(t *testing.T) {
	binding := CapabilityBinding{Kind: "Machine", Implementation: "fixture-v1"}
	block := reachBlock("fixture-node", binding.Kind, binding.Implementation, "node", reconciliation.StageMachines, nil)
	block.ContentDigest = strings.Repeat("c", 64)
	fingerprint := strings.Repeat("d", 64)
	current := func(reconciliation.Block) (ExecutionContract, bool) {
		return ExecutionContract{ContentDigest: block.ContentDigest, Fingerprint: fingerprint}, true
	}
	for _, test := range []struct {
		name        string
		bound       bool
		fingerprint string
		want        HostRelation
	}{
		{name: "matching binding", bound: true, fingerprint: fingerprint, want: Claims},
		{name: "unavailable binding", fingerprint: fingerprint, want: Realizes},
		{name: "different recorded binding", bound: true, fingerprint: strings.Repeat("e", 64), want: Realizes},
	} {
		t.Run(test.name, func(t *testing.T) {
			resolver := keptResolver{}
			if test.bound {
				resolver[binding] = linkedMachine{role: capability.ClaimsMachine, relation: Claims}
			}
			service := NewForTest(TestConfig{Capabilities: resolver, Options: Options{Contracts: current}})
			held := lineage{{
				operation: operationstore.Operation{Verb: reconciliation.Apply, Contracts: map[string]string{binding.Implementation: test.fingerprint}},
				plan:      reconciliation.Plan{Verb: reconciliation.Apply, Blocks: []reconciliation.Block{block}},
				states:    reconciliation.BlockStates{block.ID: reconciliation.BlockDone},
			}}
			progress, err := service.machineProgress(held, held.ownership())
			if got := progress[block.Object]; err != nil || len(got) != 1 || got[0].Relation != test.want || !machine.Progress(got).Realized() {
				t.Fatalf("host links = %+v, %v, want %s", got, err, test.want)
			}
		})
	}
}
