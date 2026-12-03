package baremetal

import (
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var _ lifecycle.Hosts = MachineCapability{}

func TestHostsNamesTheBlockMachine(t *testing.T) {
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Object: "machine-01"}}
	got, err := MachineCapability{}.Hosts(block)
	if err != nil {
		t.Fatal(err)
	}
	want := []capability.HostUse{{Machine: "machine-01", Use: capability.Boot}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Hosts = %v, want %v", got, want)
	}
}
