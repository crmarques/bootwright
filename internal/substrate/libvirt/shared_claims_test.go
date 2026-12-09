package libvirt

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

func externalAttachments(bridges ...string) api.FieldValue {
	attachments := []api.Value{}
	for index, bridge := range bridges {
		attachments = append(attachments, api.MapValue(text("name", fmt.Sprintf("edge-%02d", index)),
			field("libvirt", api.MapValue(text("bridge", bridge)))))
	}
	return field("segments", api.ListValue(attachments...))
}

func planned(t *testing.T, capability interface {
	Plan(context.Context, lifecycle.PlanInput) (lifecycle.CapabilityPlan, error)
}, catalog api.Catalog) []infrastructureservices.HostReservation {
	t.Helper()
	plan, err := capability.Plan(context.Background(), lifecycle.PlanInput{
		Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext},
	})
	if err != nil {
		t.Fatal(err)
	}
	return plan.Reservations
}

func attachedGuest() api.Object {
	return guest("rhel-01", field("hardware", api.MapValue(text("providerRef", "lab-libvirt"), text("profileRef", "rhel"),
		field("nics", api.ListValue(api.MapValue(text("name", "enp1s0"), text("segmentRef", "edge-00")))))))
}

func attachedCatalog(bridges ...string) api.Catalog {
	return catalogOf(controller(), provider(externalAttachments(bridges...)), networkConfig(), attachedGuest())
}

// Each Machine attached to an existing bridge claims, shared, the bridge it
// uses, so a removal of another context's managed bridge sees the use (B803,
// X1105).
func TestAnAttachingMachineClaimsItsExistingBridgeShared(t *testing.T) {
	catalog := attachedCatalog("br-edge", "br-uplink")
	reservations := planned(t, NewMachine(nil), catalog)
	if len(reservations) != 3 || reservations[2].Kind != "substrate-machine-use" || !reservations[2].Shared ||
		reservations[2].Service != "rhel-01" || !slices.Equal(reservations[2].Keys, []string{"bridge-use:br-edge"}) {
		t.Fatalf("reservations = %+v, want the shared use of br-edge alone", reservations)
	}
	if only := planned(t, NewMachine(nil), labCatalog()); len(only) != 2 {
		t.Fatalf("a Machine on a managed Network claimed %+v", only)
	}
}

// The provider host proves every existing bridge of its segments present, so
// it holds its own shared use of each, attached or not, and only its own
// removal releases it: another context cannot remove a bridge this provider's
// next apply needs.
func TestAProviderHostClaimsEveryExistingBridgeItDependsOn(t *testing.T) {
	catalog := attachedCatalog("br-edge", "br-uplink")
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext}}
	host, err := NewHost(nil).Plan(context.Background(), input)
	if err != nil || len(host.Definitions) != 1 {
		t.Fatalf("host plan = %+v (%v)", host, err)
	}
	want := infrastructureservices.HostReservation{Context: testContext, Kind: "substrate-host-use", Service: "lab-libvirt",
		Keys: []string{"bridge-use:br-edge", "bridge-use:br-uplink"}, Shared: true}
	if len(host.Reservations) != 2 || host.Reservations[0].Shared || !reflect.DeepEqual(host.Reservations[1], want) {
		t.Fatalf("the provider host claimed %+v, want its exclusive claim and %+v", host.Reservations, want)
	}
	shared, err := NewHost(nil).SharedClaims(reconciliation.Block{BlockDefinition: host.Definitions[0]})
	want.Context = ""
	if err != nil || !reflect.DeepEqual(shared, []infrastructureservices.HostReservation{want}) {
		t.Fatalf("the frozen provider host names %+v (%v), want %+v", shared, err, want)
	}
	if managed := planned(t, NewHost(nil), labCatalog()); len(managed) != 1 {
		t.Fatalf("a provider with only managed Networks claimed %+v", managed)
	}
}

func TestARemoteProviderHostQualifiesItsBridgeUseByItsHost(t *testing.T) {
	arm := provider().Spec().Get("libvirt")
	remote := provider(field("libvirt", arm.With("machineRef", api.StringValue("hypervisor")).
		With("bmcEmulation", arm.Get("bmcEmulation").With("bindAddress", api.StringValue("192.0.2.5")))), externalAttachments("br-edge"))
	catalog := catalogOf(controller(), remoteHost(), remote, networkConfig(), attachedGuest())
	plan, err := NewHost(nil).Plan(context.Background(), lifecycle.PlanInput{Verb: reconciliation.Apply,
		State: compilation.NewState(catalog, catalog, nil), Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Reservations) != 0 || len(plan.SSHReservations) != 2 || plan.SSHReservations[1].Machine != "hypervisor" ||
		plan.SSHReservations[1].Reservation.Kind != "substrate-host-use" || !slices.Equal(plan.SSHReservations[1].Reservation.Keys, []string{"bridge-use:br-edge"}) {
		t.Fatalf("reservations = %+v, ssh = %+v, want the host-qualified shared use of br-edge", plan.Reservations, plan.SSHReservations)
	}
}

func TestTakingBackAnAttachingMachineDropsItsBridgeUse(t *testing.T) {
	catalog := attachedCatalog("br-edge")
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext}}
	machine, err := NewMachine(nil).Plan(context.Background(), input)
	if err != nil || len(machine.Definitions) != 1 {
		t.Fatalf("machine plan = %+v (%v)", machine, err)
	}
	shared, err := NewMachine(nil).SharedClaims(reconciliation.Block{BlockDefinition: machine.Definitions[0]})
	if err != nil || !slices.ContainsFunc(shared, func(claim infrastructureservices.HostReservation) bool {
		return claim.Kind == "substrate-machine-use" && slices.Equal(claim.Keys, []string{"bridge-use:br-edge"})
	}) {
		t.Fatalf("the frozen Machine names %+v (%v), want its bridge use, so a staged take-back drops it", shared, err)
	}
}

func TestARemoteMachineQualifiesItsBridgeUseByItsHost(t *testing.T) {
	arm := provider().Spec().Get("libvirt")
	remote := provider(field("libvirt", arm.With("machineRef", api.StringValue("hypervisor")).
		With("bmcEmulation", arm.Get("bmcEmulation").With("bindAddress", api.StringValue("192.0.2.5")))), externalAttachments("br-edge"))
	catalog := catalogOf(controller(), remoteHost(), remote, networkConfig(), attachedGuest())
	plan, err := NewMachine(nil).Plan(context.Background(), lifecycle.PlanInput{Verb: reconciliation.Apply,
		State: compilation.NewState(catalog, catalog, nil), Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext}})
	if err != nil {
		t.Fatal(err)
	}
	var use []lifecycle.SSHReservation
	for _, claim := range plan.SSHReservations {
		if claim.Reservation.Kind == "substrate-machine-use" {
			use = append(use, claim)
		}
	}
	if len(use) != 1 || use[0].Machine != "hypervisor" || !use[0].Reservation.Shared || !slices.Equal(use[0].Reservation.Keys, []string{"bridge-use:br-edge"}) {
		t.Fatalf("ssh reservations = %+v, want one host-qualified shared bridge use", plan.SSHReservations)
	}
	for _, claim := range plan.Reservations {
		if claim.Kind == "substrate-machine-use" {
			t.Fatalf("a remote Machine published its bridge use unqualified: %+v", claim)
		}
	}
}

// The external bridges one Machine uses come from its provider's segments,
// so the provider bound keeps the Machine's use reservation within its keys.
func TestTheExternalBridgeBoundKeepsTheUseReservationWithinItsKeys(t *testing.T) {
	if substrate.MaxExternalBridges != infrastructureservices.MaxReservationKeys {
		t.Fatalf("%d external bridges against the %d keys one reservation holds", substrate.MaxExternalBridges, infrastructureservices.MaxReservationKeys)
	}
}

// A frozen machine block names exactly the shared claims its plan made, so a
// staged destroy that takes it back drops them.
func TestAFrozenBlockNamesTheSharedClaimItsPlanMade(t *testing.T) {
	for name, catalog := range map[string]api.Catalog{"a managed segment": labCatalog(), "an existing bridge": attachedCatalog("br-edge")} {
		plan, err := NewMachine(nil).Plan(context.Background(), lifecycle.PlanInput{
			Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
			Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext},
		})
		if err != nil || len(plan.Definitions) != 1 {
			t.Fatalf("%s: plan = %+v (%v)", name, plan, err)
		}
		shared, err := NewMachine(nil).SharedClaims(reconciliation.Block{BlockDefinition: plan.Definitions[0]})
		var want []infrastructureservices.HostReservation
		for _, claim := range plan.Reservations[1:] {
			claim.Context = ""
			want = append(want, claim)
		}
		if err != nil || !reflect.DeepEqual(shared, want) {
			t.Fatalf("%s: shared claims = %+v (%v), want %+v", name, shared, err, want)
		}
	}
}
