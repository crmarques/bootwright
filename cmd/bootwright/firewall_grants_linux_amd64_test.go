package main

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
)

func TestTheEmulatedBMCGrantPrecedesItsRedfishDialers(t *testing.T) {
	t.Parallel()
	state, name := emulatedBMCGrantInput(t)
	plan, err := productionPlan(t, state, name)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	const publisher, dialer = "machine-rhel-01", "os-install-rhel-01"
	grantID := hostfirewall.FirewallBlockID("controller")
	grant, found := plan.Block(grantID)
	if !found {
		t.Fatal("the emulated BMC listener has no firewall grant")
	}
	request, err := hostfirewall.DecodeFirewallRequest(grant.Request)
	if err != nil || !slices.ContainsFunc(request.Services, func(service hostfirewall.FirewallService) bool { return service.Publisher == publisher }) {
		t.Fatalf("the firewall grants %+v (%v), missing %s", request.Services, diagnostics.Of(err), publisher)
	}
	bmc, found := plan.Block(publisher)
	if !found || !slices.Contains(bmc.Dependencies, grantID) {
		t.Errorf("%s waits for %v, missing firewall grant %s", publisher, bmc.Dependencies, grantID)
	}
	consumer, found := plan.Block(dialer)
	if !found || !slices.Contains(consumer.Dependencies, publisher) {
		t.Errorf("%s waits for %v, missing BMC publisher %s", dialer, consumer.Dependencies, publisher)
	}
}

func emulatedBMCGrantInput(t *testing.T) (*compilation.State, string) {
	t.Helper()
	const fixture = "lab-rhel"
	state, _ := compileAcceptance(t, corpusSources(t, fixture))
	catalog := state.Effective()
	controller, _ := catalog.Find(api.Machine, "controller")
	address, _ := controller.Spec().Get("network", "addresses").Named("name", "ip")
	objects := catalog.Objects()
	for index, object := range objects {
		switch object.Kind() {
		case api.Machine:
			if object.Name() == controller.Name() {
				objects[index] = object.WithSpec(object.Spec().WithPath(api.StringValue("managed"), "firewall", "management"))
			}
		case api.InfraProvider:
			objects[index] = object.WithSpec(object.Spec().WithPath(address.Get("address"), "libvirt", "bmcEmulation", "bindAddress"))
		}
	}
	catalog = api.NewCatalog(objects)
	return compilation.NewState(catalog, catalog, nil), fixture
}
