//go:build linux && amd64

package main

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/clients"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine/hardware"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestManagedControllerFirewallPrecedesReadinessAndRechecksBeforeListenerEffects(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "libvirt-3-nodes-ceph"))
	objects := state.Effective().Objects()
	for i, object := range objects {
		if object.Kind() == api.Machine && object.Name() == "controller" {
			objects[i] = object.WithSpec(object.Spec().WithPath(api.StringValue("managed"), "firewall", "management"))
		}
	}
	catalog := api.NewCatalog(objects)
	state = compilation.NewState(catalog, catalog, nil)
	definitions, err := reconciliation.ResolveRequirements(productionDefinitions(t, state, "lab"))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	definitions, err = lifecycle.DependOnController(resolver, definitions)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	firewall, found := plan.Block(hostfirewall.FirewallBlockID("controller"))
	if !found {
		t.Fatal("no controller firewall block")
	}
	controller, found := plan.Block(clients.BlockID)
	if !found || !slices.Contains(controller.Dependencies, firewall.ID) {
		t.Fatal("controller does not wait for its firewall")
	}
	selection, _ := reconciliation.ParseSelection([]string{"controller"}, "")
	selection, _ = selection.Bind(plan)
	if !selection.Admits(firewall) {
		t.Fatal("controller-only apply omits firewall preparation")
	}
	request, err := hostfirewall.DecodeFirewallRequest(firewall.Request)
	if err != nil || !request.Direct {
		t.Fatal(request, err)
	}
	ports := map[int]bool{}
	for _, service := range request.Services {
		for _, port := range service.Ports {
			ports[port.Number] = true
		}
	}
	if !ports[8080] || !ports[8443] {
		t.Fatalf("missing artifact listener ports: %v", ports)
	}
	sockets, err := controllerSockets(catalog, "lab")
	if err != nil {
		t.Fatal(err)
	}
	probe := &firewallProbe{status: "closed"}
	var listener reconciliation.Block
	for _, socket := range sockets {
		if candidate, ok := plan.Block(socket.Block); ok {
			listener = candidate
			break
		}
	}
	if listener.ID == "" {
		t.Fatal("no listener")
	}
	if err := admitWith(listenerAdmission{inspector: probe}, lifecycle.AdmissionRequest{ContextName: "lab", Catalog: catalog, Plan: plan, Starting: []reconciliation.Block{firewall, listener}}); err != nil {
		t.Fatal("repair refused before firewall runs", err)
	}
	if err := admitWith(blockFirewallAdmission{inspector: probe}, lifecycle.AdmissionRequest{Plan: plan, Block: listener}); err == nil {
		t.Fatal("started a listener before its live firewall proof")
	}
	probe.status = "open"
	if err := admitWith(blockFirewallAdmission{inspector: probe}, lifecycle.AdmissionRequest{Plan: plan, Block: listener}); err != nil {
		t.Fatal(err)
	}
	probe.status = "closed"
	if err := admitWith(listenerAdmission{inspector: probe}, lifecycle.AdmissionRequest{ContextName: "lab", Catalog: catalog, Plan: plan, Starting: []reconciliation.Block{listener}}); err == nil {
		t.Fatal("deferred admission when firewall is not being prepared")
	}
}

func TestManagedBridgeFirewallGrantsWaitForTheProviderButDaemonPreparationDoesNot(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, exampleDirectory(t, "libvirt-3-nodes-ceph"))
	objects := state.Effective().Objects()
	for i, object := range objects {
		if object.Kind() == api.Machine && object.Name() == "controller" {
			objects[i] = object.WithSpec(object.Spec().WithPath(api.StringValue("managed"), "firewall", "management"))
		}
		if object.Spec().Get("management").Text() == "managed" && object.Spec().Get("machineRef").Text() == "controller" {
			spec := object.Spec().With("bindAddress", api.StringValue("198.51.100.1"))
			objects[i] = object.WithSpec(spec)
		}
	}
	catalog := api.NewCatalog(objects)
	state = compilation.NewState(catalog, catalog, nil)
	definitions, err := reconciliation.ResolveRequirements(productionDefinitions(t, state, "lab"))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	definitions, err = lifecycle.DependOnController(buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{}), definitions)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	preparation, ok := plan.Block(hostfirewall.FirewallPreparationBlockID("controller"))
	if !ok || len(preparation.Dependencies) != 0 {
		t.Fatalf("daemon waits for its own consumers: %+v", preparation)
	}
	grant, ok := plan.Block(hostfirewall.FirewallBlockID("controller"))
	if !ok {
		t.Fatal("no listener grant")
	}
	controller, _ := plan.Block(clients.BlockID)
	if !slices.Contains(controller.Dependencies, preparation.ID) || slices.Contains(controller.Dependencies, grant.ID) {
		t.Fatalf("controller waits for %v, want firewall preparation without its bridge grant", controller.Dependencies)
	}
	waitsForProvider := false
	for _, dependency := range grant.Dependencies {
		block, _ := plan.Block(dependency)
		if block.Kind == string(api.InfraProvider) {
			waitsForProvider = true
		}
	}
	if !waitsForProvider {
		t.Fatalf("grant does not wait for its bridge: %+v", grant)
	}
}

func TestAControllerOnlyApplyLeavesAnEnrolledRemoteHostAlone(t *testing.T) {
	t.Parallel()
	state, _ := compileAcceptance(t, contractSources(t, "lab-rhel+enrollment"))
	objects := state.Effective().Objects()
	for i, object := range objects {
		if object.Kind() == api.Machine && object.Name() == "enrolled" {
			objects[i] = object.WithSpec(object.Spec().WithPath(api.StringValue("managed"), "firewall", "management"))
		}
	}
	catalog := api.NewCatalog(objects)
	state = compilation.NewState(catalog, catalog, nil)
	definitions, err := reconciliation.ResolveRequirements(productionDefinitions(t, state, "lab"))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	definitions, err = lifecycle.DependOnController(buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{}), definitions)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	preparation := hostfirewall.FirewallPreparationBlockID("enrolled")
	remote := []string{reconciliation.BlockIdentity("machine-enrollment-", "enrolled"), hardware.BlockID("enrolled"), preparation}
	if _, planned := plan.Block(hostfirewall.FirewallBlockID("enrolled")); planned {
		remote = append(remote, hostfirewall.FirewallBlockID("enrolled"))
	}
	controller, found := plan.Block(clients.BlockID)
	if !found {
		t.Fatal("no controller block")
	}
	ancestors := firewallAncestors(plan, controller.ID)
	selection, err := reconciliation.ParseSelection([]string{"controller"}, "")
	if err != nil {
		t.Fatal(err)
	}
	selection, bound := selection.Bind(plan)
	if !bound {
		t.Fatal("the controller selection does not bind to the plan")
	}
	for _, id := range remote {
		block, planned := plan.Block(id)
		if !planned {
			t.Fatalf("the plan has no %s", id)
		}
		if slices.Contains(controller.Dependencies, id) || ancestors[id] {
			t.Fatalf("the controller block waits for the enrolled host's %s", id)
		}
		if selection.Admits(block) {
			t.Fatalf("a controller-only selection admits the enrolled host's %s", id)
		}
	}
	if !selection.Admits(controller) {
		t.Fatal("a controller-only selection omits the controller block")
	}
	prepared, _ := plan.Block(preparation)
	if !slices.Contains(prepared.Dependencies, clients.BlockID) {
		t.Fatalf("the enrolled host's firewall preparation does not wait for the controller: %v", prepared.Dependencies)
	}
}
