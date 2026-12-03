package agentinstall

import (
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var _ lifecycle.Hosts = InstallCapability{}

func TestInstallBootsEveryNodeMachineItsRequestNames(t *testing.T) {
	install := placedNodes(t)
	got, err := InstallCapability{}.Hosts(placementExecution(t, install).Block)
	if err != nil {
		t.Fatal(err)
	}
	want := []capability.HostUse{}
	for _, node := range install.Nodes {
		want = append(want, capability.HostUse{Machine: node.Machine, Use: capability.Boot})
	}
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("Hosts = %v, want %v", got, want)
	}
}
