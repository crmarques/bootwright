//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
)

func TestComposedAutomaticDiscoveryPlansFleetProofWithoutInstallation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	catalog, _ := discoveryRefinementCatalogs(t)
	controller, err := lifecycle.ControllerMachine(catalog)
	if err != nil {
		t.Fatal(err)
	}
	objects := catalog.Objects()
	sources := []api.Value{api.MapValue(api.FieldValue{Name: "ip", Value: api.StringValue("192.0.2.10")})}
	for _, object := range objects {
		if object.Kind() == api.Machine && api.MachineInstalled(object) {
			if address, declared := infrastructureservices.AddressOf(object, object.Spec().Get("network", "installAddressRef").Text()); declared {
				sources = append(sources, api.MapValue(api.FieldValue{Name: "ip", Value: api.StringValue(address)}))
			}
		}
	}
	for i, object := range objects {
		if object.Kind() != api.Machine {
			continue
		}
		spec := object.Spec()
		switch {
		case object.Name() == controller:
			objects[i] = object.WithSpec(spec.WithPath(api.StringValue("managed"), "firewall", "management"))
		case api.MachineInstalled(object):
			objects[i] = object.WithSpec(spec.WithPath(api.ListValue(sources...), "firewall", "ssh", "allowedSources"))
		}
	}
	catalog = api.NewCatalog(objects)
	resolver := buildCapabilities(systemClock{}, controllerDependencies{}, exampleMediaRecords{})
	preparations := discoveryPreparations(resolver)
	if len(preparations) != 1 || preparations[0].Automatic == nil {
		t.Fatal("automatic inventory is not registered")
	}
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: "automatic-inventory", Incarnation: "example-incarnation"}, Controller: controller, State: compilation.NewState(catalog, catalog, nil), AppliedEvidence: func(context.Context, string, string) ([]lifecycle.BlockEvidence, error) { return nil, nil }}
	definition := preparations[0]
	selection, err := reconciliation.ParseSelection([]string{"controller"}, "")
	if err != nil {
		t.Fatal(err)
	}
	targets, err := definition.Automatic(ctx, input, selection)
	if err != nil || len(targets) == 0 {
		t.Fatalf("fleet inventory: %v %v", targets, err)
	}
	slices.Sort(targets)
	input.Preparation = &reconciliation.PreparationScope{Kind: definition.Kind, Command: "apply", Targets: targets, PreparePrerequisites: true}
	if err := definition.Validate(ctx, input, *input.Preparation); err != nil {
		t.Fatal(err)
	}
	options := offlineOptions()
	options.Preparations = preparations
	prepared, err := lifecycle.PlanPreparationOffline(ctx, resolver, options, input.Context, input.State, nil, *input.Preparation)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	manualScope := *input.Preparation
	manualScope.Command = definition.Command
	manual, err := lifecycle.PlanPreparationOffline(ctx, resolver, options, input.Context, input.State, nil, manualScope)
	if err != nil || !slices.EqualFunc(prepared.Plan.Blocks, manual.Plan.Blocks, func(a, b reconciliation.Block) bool {
		return a.ID == b.ID && a.Implementation == b.Implementation && a.ContentDigest == b.ContentDigest && a.Stage == b.Stage && bytes.Equal(a.Request, b.Request)
	}) {
		t.Fatalf("manual and automatic discovery froze different native procedures: %v", err)
	}
	plan := prepared.Plan
	for _, block := range plan.Blocks {
		if block.Implementation == hostfirewall.FirewallImplementation && block.Object != controller {
			t.Fatalf("preparation admitted installed-host firewall %s", block.ID)
		}
		if len(block.Consumes) != 0 || block.Implementation == installation.Implementation || block.Implementation == physicalerase.EraseImplementation {
			t.Fatalf("preparation admitted destructive block %s", block.ID)
		}
		if block.Implementation == baremetal.Implementation {
			request, err := baremetal.DecodeRequest(block.Request)
			if err != nil || request.RootVolumeRef != nil {
				t.Fatalf("discovery retained a Redfish root-volume selector: %v", err)
			}
		}
	}
	selection, _ = selection.Bind(plan)
	for _, block := range plan.Blocks {
		if block.Stage == reconciliation.StageMachines && selection.Admits(block) {
			t.Fatalf("controller selection admits machine work %s", block.ID)
		}
		if block.Kind == string(api.ArtifactServer) && !slices.Contains(block.Dependencies, hostfirewall.FirewallBlockID(controller)) {
			t.Fatalf("artifact server %s does not wait for the controller firewall", block.ID)
		}
	}
	for _, id := range []string{hostfirewall.FirewallPreparationBlockID(controller), hostfirewall.FirewallBlockID(controller)} {
		block, found := plan.Block(id)
		if !found || !selection.Admits(block) {
			t.Fatalf("controller selection omits %s", id)
		}
	}
}
