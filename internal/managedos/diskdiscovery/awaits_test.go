package diskdiscovery

import (
	"errors"
	"fmt"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// A preparation sets aside only an error that is wholly the inventory its
// targets supply: the missing inventory, or a refusal naming a target whose
// Linux root preflight still awaits its identity. A joined or wrapped error,
// or one naming another Machine, refuses.
func TestAwaitsInventoryAcceptsOnlyTheTargetsPendingInventory(t *testing.T) {
	t.Parallel()
	preflight := api.MapValue(api.FieldValue{Name: "linuxPreflight", Value: api.MapValue(api.FieldValue{Name: "imageRef", Value: api.StringValue("boot")})})
	pending := func(name string) api.Object {
		return api.NewObject(api.Machine, name, api.Value{}, api.MapValue(api.FieldValue{Name: "hardware", Value: api.MapValue(api.FieldValue{Name: "rootDisk", Value: preflight})}))
	}
	catalog := api.NewCatalog([]api.Object{pending("node-01"), pending("node-02")})
	scope := reconciliation.PreparationScope{Kind: DiscoveryPreparation, Command: "machine discover", Targets: []string{"node-01"}, PreparePrerequisites: true}
	naming := func(name string) error {
		failure := discoveryRootUnprovable.Fail("pending", "r").(*diagnostics.Failure)
		failure.Diagnostics[0].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: name}
		return failure
	}
	missing := discoveryInventoryMissing.Fail("m", "r")
	other := discoveryRootUnprovable.Fail("o", "r")
	for name, row := range map[string]struct {
		err    error
		awaits bool
	}{
		"missing":                   {missing, true},
		"a pending target":          {naming("node-01"), true},
		"a pending non-target":      {naming("node-02"), false},
		"missing joined plain":      {errors.Join(missing, errors.New("x")), false},
		"plain joined missing":      {errors.Join(errors.New("x"), missing), false},
		"missing joined other":      {errors.Join(missing, other), false},
		"missing wrapped":           {fmt.Errorf("%w: also %v", missing, errors.New("x")), false},
		"another failure":           {other, false},
		"a plain error":             {errors.New("x"), false},
		"a failure with no entries": {&diagnostics.Failure{}, false},
	} {
		if got := AwaitsInventory(scope, catalog, row.err); got != row.awaits {
			t.Errorf("%s: awaits %v, want %v", name, got, row.awaits)
		}
	}
}
