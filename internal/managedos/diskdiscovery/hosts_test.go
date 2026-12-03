package diskdiscovery

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var _ lifecycle.Hosts = Capability{}

func TestDiscoveryBootsTheMachineItInventories(t *testing.T) {
	ctx := context.Background()
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: testContext, Incarnation: "example-incarnation"}, State: compilation.NewState(discoveryCatalog(), discoveryCatalog(), nil), Controller: "controller"}
	root := inventoryDisk("EXAMPLE-OS", "0x5000000000000001", 1<<30)
	owner := New(&inventoryRunner{t: t, disks: []diskselection.Disk{root}}).WithNonces(func() (string, error) { return strings.Repeat("a", 64), nil }).WithMedia(labMedia()).
		WithIdentities(volumePins{machine.HardwareIdentity{UUID: "11111111-2222-3333-4444-555555555555"}}).
		WithProtections(func(api.Catalog, api.Object) ([]diskselection.DiskIdentity, error) { return nil, nil })
	input.AppliedEvidence = func(context.Context, string, string) ([]lifecycle.BlockEvidence, error) { return nil, nil }
	plan, err := owner.Plan(ctx, input)
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %v (%v)", plan.Definitions, err)
	}
	definitions := slices.Clone(plan.Definitions)
	definitions[0].Requires = nil
	frozen, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(err)
	}
	block := frozen.Blocks[0]
	got, err := owner.Hosts(block)
	if err != nil {
		t.Fatal(err)
	}
	want := []capability.HostUse{{Machine: block.Object, Use: capability.Boot}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Hosts = %v, want %v", got, want)
	}
}
