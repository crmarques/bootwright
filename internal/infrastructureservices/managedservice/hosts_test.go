package managedservice

import (
	"context"
	"reflect"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestAServiceListensOnItsPlacementMachineUnlessLocal(t *testing.T) {
	remote := api.NewObject(api.Machine, "services", api.Value{}, api.MapValue(
		field("os", api.MapValue(field("provided", api.MapValue()))),
		field("network", api.MapValue(field("addresses", api.ListValue(api.MapValue(text("name", "ip"), text("address", "192.0.2.9")))))),
		field("access", api.MapValue(field("ssh", api.MapValue(text("addressRef", "ip"), text("knownHostsRef", "host-key"), field("auth", api.MapValue(text("privateKeyRef", "services-key"))))))),
	))
	placed := api.NewObject(api.Proxy, "lab-proxy", api.Value{}, api.MapValue(
		text("management", "managed"), text("machineRef", "services"), text("implementation", "squid"),
		text("bindAddress", "192.0.2.9"), field("port", api.IntegerValue("3128")),
		field("endpoints", api.ListValue(api.MapValue(text("name", "ip"), text("addressRef", "ip")))),
	))
	for name, test := range map[string]struct {
		objects []api.Object
		want    []capability.HostUse
	}{
		"local":  {[]api.Object{controller(), service(api.Proxy, "lab-proxy")}, []capability.HostUse{}},
		"remote": {[]api.Object{controller(), remote, placed}, []capability.HostUse{{Machine: "services", Use: capability.Listens}}},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := catalogOf(test.objects...)
			owner := NewCapability(testDefinition(), nil)
			plan, err := owner.Plan(context.Background(), lifecycle.PlanInput{
				Verb: reconciliation.Apply, Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext, OwnershipID: testOwner},
				State: compilation.NewState(catalog, catalog, nil),
			})
			if err != nil || len(plan.Definitions) != 1 {
				t.Fatalf("plan = %+v (%v)", plan, err)
			}
			got, err := owner.Hosts(reconciliation.Block{BlockDefinition: plan.Definitions[0]})
			if err != nil || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("Hosts = %v (%v), want %v", got, err, test.want)
			}
		})
	}
}
