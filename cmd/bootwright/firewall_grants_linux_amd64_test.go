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
	if err != nil || !slices.ContainsFunc(request.Restrictions, func(rule hostfirewall.FirewallRestriction) bool {
		return rule.Publisher == publisher && rule.Destination != "" && len(rule.Sources) != 0
	}) {
		t.Fatalf("the firewall restrictions %+v (%v) are missing the grant for %s", request.Restrictions, diagnostics.Of(err), publisher)
	}
	if slices.ContainsFunc(request.Services, func(service hostfirewall.FirewallService) bool { return service.Publisher == publisher }) {
		t.Errorf("%s also has an unrestricted grant", publisher)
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

func TestAnEmulatedBMCOnARemoteProviderRequiresAManagedFirewall(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, corpusSources(t, "lab-rhel+remote-provider"))
	objects := state.Effective().Objects()
	for index, object := range objects {
		switch {
		case object.Kind() == api.InfraProvider && object.Name() == "lab-libvirt":
			spec := object.Spec().WithPath(api.StringValue("hypervisor"), "libvirt", "machineRef").
				WithPath(api.StringValue("192.0.2.30"), "libvirt", "bmcEmulation", "bindAddress")
			objects[index] = object.WithSpec(spec)
		case object.Kind() == api.Machine && object.Name() == "hypervisor":
			objects[index] = object.WithSpec(object.Spec().WithPath(api.StringValue("external"), "firewall", "management"))
		}
	}
	catalog := api.NewCatalog(objects)
	requirements, err := serviceHostPorts(catalog)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	_, err = hostfirewall.FirewallRequests(catalog, "controller", "lab", requirements)
	if report := diagnostics.Of(err); len(report) == 0 || report[0].Code != "firewall.listener-unenforceable" {
		t.Fatalf("plan refusal = %+v", report)
	}
}
