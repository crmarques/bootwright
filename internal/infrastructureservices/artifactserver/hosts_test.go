package artifactserver

import (
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var _ lifecycle.Hosts = Capability{}

func TestAServerListensOnItsPlacementMachineUnlessLocal(t *testing.T) {
	requests, err := Requests(catalogOf(controller(), artifactServer()), "controller", testIdentity)
	if err != nil {
		t.Fatal(err)
	}
	local := requests[0]
	remote := local
	remote.Placement = Placement{Connection: connectionSSH, Machine: "services", Address: "192.0.2.1", Port: 22, User: "root", PrivateKeyRef: "services-key", KnownHostsRef: "services-host-key"}
	for name, test := range map[string]struct {
		request Request
		want    []capability.HostUse
	}{
		"local":  {local, []capability.HostUse{}},
		"remote": {remote, []capability.HostUse{{Machine: "services", Use: capability.Listens}}},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := test.request.Canonical()
			if err != nil {
				t.Fatal(err)
			}
			got, err := New(nil, fixedClock{}).Hosts(reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: data}})
			if err != nil || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("Hosts = %v (%v), want %v", got, err, test.want)
			}
		})
	}
}
