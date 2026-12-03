package diskdiscovery

import (
	"errors"
	"fmt"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// A preparation sets aside only an error that is wholly the inventory
// discovery supplies: the missing inventory, or a Machine's refusal for its
// pending Linux root identity, named by that reason. A joined or wrapped
// error, another reason naming a pending Machine, or the pending reason
// naming a Machine with its identity refuses.
func TestAwaitsInventoryAcceptsOnlyThePendingInventory(t *testing.T) {
	t.Parallel()
	physical := func(name string, root api.Value) api.Object {
		return api.NewObject(api.Machine, name, api.Value{}, api.MapValue(api.FieldValue{Name: "hardware", Value: api.MapValue(
			api.FieldValue{Name: "bmc", Value: api.MapValue(api.FieldValue{Name: "address", Value: api.StringValue("https://bmc.example.test/redfish/v1/Systems/1")})},
			api.FieldValue{Name: "rootDisk", Value: root})}))
	}
	preflight := api.FieldValue{Name: "linuxPreflight", Value: api.MapValue(api.FieldValue{Name: "imageRef", Value: api.StringValue("boot")})}
	catalog := api.NewCatalog([]api.Object{
		physical("node-01", api.MapValue(preflight)),
		physical("node-02", api.MapValue(preflight)),
		physical("node-03", api.MapValue(preflight, api.FieldValue{Name: "wwn", Value: api.StringValue("0x5000000000000003")})),
	})
	scope := reconciliation.PreparationScope{Kind: DiscoveryPreparation, Command: "machine discover", Targets: []string{"node-01"}, PreparePrerequisites: true}
	naming := func(name, message string) error {
		failure := discoveryRootUnprovable.Fail(message, "r").(*diagnostics.Failure)
		failure.Diagnostics[0].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: name}
		return failure
	}
	pendingReason := func(name string) string {
		return "Machine/" + name + " declares a Linux root preflight without its root identity"
	}
	missing := discoveryInventoryMissing.Fail("m", "r")
	other := discoveryRootUnprovable.Fail("o", "r")
	for name, row := range map[string]struct {
		err    error
		awaits bool
	}{
		"missing":                                {missing, true},
		"a pending target's reason":              {naming("node-01", pendingReason("node-01")), true},
		"another pending Machine's reason":       {naming("node-02", pendingReason("node-02")), true},
		"another reason naming a pending target": {naming("node-01", "the root is unprovable"), false},
		"the reason of another pending Machine":  {naming("node-01", pendingReason("node-02")), false},
		"the reason naming a Machine identified": {naming("node-03", pendingReason("node-03")), false},
		"missing joined plain":                   {errors.Join(missing, errors.New("x")), false},
		"plain joined missing":                   {errors.Join(errors.New("x"), missing), false},
		"missing joined other":                   {errors.Join(missing, other), false},
		"missing wrapped":                        {fmt.Errorf("%w: also %v", missing, errors.New("x")), false},
		"another failure":                        {other, false},
		"a plain error":                          {errors.New("x"), false},
		"a failure with no entries":              {&diagnostics.Failure{}, false},
	} {
		if got := AwaitsInventory(scope, catalog, row.err); got != row.awaits {
			t.Errorf("%s: awaits %v, want %v", name, got, row.awaits)
		}
	}
}
