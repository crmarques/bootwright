package hostfirewall

import (
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var _ lifecycle.Hosts = Capability{}

func TestFirewallIsPlacedOnItsMachine(t *testing.T) {
	got, err := Capability{}.Hosts(firewallBlock(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []capability.HostUse{{Machine: firewallMachine, Use: capability.Placed}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Hosts = %v, want %v", got, want)
	}
}
