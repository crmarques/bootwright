package installation

import (
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var _ lifecycle.Hosts = Capability{}

func TestHostsNamesTheBlockMachine(t *testing.T) {
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Object: "machine-01"}}
	got, err := Capability{}.Hosts(block)
	if err != nil {
		t.Fatal(err)
	}
	want := []capability.HostUse{{Machine: "machine-01", Use: capability.Boot}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Hosts = %v, want %v", got, want)
	}
}

func TestATreeIsPlacedOnItsArtifactServerMachineUnlessLocal(t *testing.T) {
	execution, request := treeFixture(t)
	if got, err := (TreeCapability{}).Hosts(execution.Block); err != nil || len(got) != 0 {
		t.Fatalf("a controller tree names hosts %v (%v)", got, err)
	}
	request.Placement = machine.Placement{Connection: machine.ConnectionInstalled, Machine: "mirror"}
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	execution.Block.Request = canonical
	got, err := (TreeCapability{}).Hosts(execution.Block)
	if want := []capability.HostUse{{Machine: "mirror", Use: capability.Placed}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Hosts = %v (%v), want %v", got, err, want)
	}
}
