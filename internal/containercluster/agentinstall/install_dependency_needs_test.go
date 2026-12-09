package agentinstall

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestTheInstallWaitsForTheControllersDNSServers(t *testing.T) {
	for _, management := range []string{"managed", "external"} {
		t.Run(management, func(t *testing.T) {
			objects := singleNodeCatalog().Objects()
			selection := api.MapValue(text("serverRef", "host-dns"))
			spec := api.MapValue(text("management", "external"), text("address", "192.0.2.53"))
			if management == "managed" {
				selection = selection.With("endpointRef", api.StringValue("ip"))
				spec = nameService().Spec()
			}
			for index, object := range objects {
				if object.Kind() == api.Machine && object.Name() == "controller" {
					objects[index] = object.WithSpec(object.Spec().WithPath(api.ListValue(selection), "network", "inline", "dns"))
				}
			}
			objects = append(objects, api.NewObject(api.DNSServer, "host-dns", api.Value{}, spec))
			definition := installPlan(t, api.NewCatalog(objects), reconciliation.Apply).Definitions[0]
			want := reconciliation.ObjectRef{Kind: string(api.DNSServer), Object: "host-dns", Family: infrastructureservices.ManagedServiceFamily}
			if found := slices.Contains(definition.Requires, want); found != (management == "managed") {
				t.Fatalf("%s resolver requirement present=%v in %v", management, found, definition.Requires)
			}
		})
	}
}

func TestDroppingTheFamilyLessMachineNeedKeepsThePreflightOrdered(t *testing.T) {
	catalog, _ := preflightCatalog()
	install := installPlan(t, catalog, reconciliation.Apply).Definitions[0]
	install.Requires = slices.DeleteFunc(install.Requires, func(need reconciliation.ObjectRef) bool {
		return need.Kind == string(api.Machine) && (need.Family == "" || need.Family == reconciliation.EveryBlock)
	})
	definitions := []reconciliation.BlockDefinition{install}
	preflightIDs := []string{diskdiscovery.DiscoveryBlockID("metal-01"), diskdiscovery.DiscoveryBlockID("metal-02")}
	for index, name := range []string{"metal-01", "metal-02"} {
		definitions = append(definitions, reconciliation.BlockDefinition{
			ID: preflightIDs[index], Kind: string(api.Machine), Object: name, Family: installation.DiscoveryFamily,
		})
	}
	for _, need := range install.Requires {
		if need.Family == installation.DiscoveryFamily {
			continue
		}
		definitions = append(definitions, reconciliation.BlockDefinition{
			ID: need.Object + "-provider", Kind: need.Kind, Object: need.Object, Family: need.Family,
		})
	}
	resolved, err := reconciliation.ResolveRequirements(definitions)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range preflightIDs {
		if waits := resolved[0].Dependencies; !slices.Contains(waits, id) {
			t.Errorf("install waits for %v, missing %s after dropping the broad Machine need", waits, id)
		}
	}
}
