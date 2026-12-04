package kubevirt

import (
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A block whose request does not decode still links the Machine it names,
// so the engine finds that Machine's own step, and reports the decode error.
func TestAVirtualMachineWhoseRequestDoesNotDecodeStillRealizesItsMachine(t *testing.T) {
	t.Parallel()
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "damaged", Kind: "Machine", Object: "node-a", Request: []byte("{")}}
	facts, err := NewMachine(nil).Facts(block)
	if err == nil || len(facts.Hosts) == 0 || facts.Hosts[0] != (lifecycle.HostLink{Machine: "node-a", Relation: lifecycle.Realizes}) || facts.OnlineRemoval {
		t.Fatalf("a damaged block answered %+v (%v), want its Machine linked Realizes and no online removal", facts, err)
	}
}
