package lifecycle

import (
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/addons"
	"github.com/crmarques/bootwright/internal/containercluster"
	"github.com/crmarques/bootwright/internal/desiredstate/customplaybooks"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/managedos"
	"github.com/crmarques/bootwright/internal/storage"
	"github.com/crmarques/bootwright/internal/substrate"
)

// domainEffects composes every domain root's effect-bearing predicate as
// composition does, so the engine's tests read the domains' own answers.
func domainEffects(object api.Object) (Bearing, bool) {
	if reason, bears := infrastructureservices.EffectBearing(object); bears {
		return Bearing{Reason: reason, Remedy: infrastructureservices.UnclaimedRemedy(object), Shared: true, Machine: infrastructureservices.Placement(object)}, true
	}
	for _, predicate := range []func(api.Object) (string, bool){
		substrate.EffectBearing, managedos.EffectBearing, containercluster.EffectBearing,
		storage.EffectBearing, addons.EffectBearing, customplaybooks.EffectBearing,
	} {
		if reason, bears := predicate(object); bears {
			return Bearing{Reason: reason}, true
		}
	}
	return Bearing{}, false
}

// claimsKinds is a build whose implementations claim every object of their
// bound kinds.
func claimsKinds(kinds []string) func(api.Object) bool {
	return func(object api.Object) bool { return slices.Contains(kinds, string(object.Kind())) }
}

// unclaimedCase is a selected graph one row of the unclaimed-object table
// refuses, the kinds this build claims, and the object and kind its row names.
type unclaimedCase struct {
	catalog api.Catalog
	claimed []string
	object  api.Object
	claims  func(api.Object) bool
}

// TestUnclaimedObjectTableMatchesTheEngine holds the engine's refusal of what
// no capability claims to the state owner's table: every row refuses its graph
// with exactly its reason and remedy, an input of the same kind is never
// refused, and a row added or removed on either side fails here.
func TestUnclaimedObjectTableMatchesTheEngine(t *testing.T) {
	t.Parallel()
	managed := func(kind api.Kind, name, management string) api.Object {
		return api.NewObject(kind, name, api.Value{}, api.MapValue(api.FieldValue{Name: "management", Value: api.StringValue(management)}))
	}
	machine := func(name string, provided bool) api.Object {
		system := "clusterInstalled"
		if provided {
			system = "provided"
		}
		return api.NewObject(api.Machine, name, api.Value{}, api.MapValue(
			api.FieldValue{Name: "os", Value: api.MapValue(api.FieldValue{Name: system, Value: api.MapValue()})}))
	}
	playbook := func(name string, enabled bool) api.Object {
		return api.NewObject(api.CustomPlaybook, name, api.Value{}, api.MapValue(api.FieldValue{Name: "enabled", Value: api.BoolValue(enabled)}))
	}
	providedStep := func(name, step string) api.Object {
		return api.NewObject(api.Machine, name, api.Value{}, api.MapValue(api.FieldValue{Name: "os", Value: api.MapValue(
			api.FieldValue{Name: "provided", Value: api.MapValue(api.FieldValue{Name: step, Value: api.MapValue()})})}))
	}
	updated, registered := providedStep("updated", "updates"), providedStep("registered", "subscription")
	storage := api.NewObject(api.CephCluster, "ceph", api.Value{}, api.MapValue())
	proxy := managed(api.Proxy, "lab-proxy", "managed")
	bare := machine("bare", false)
	tune := playbook("tune", true)
	cases := map[string]unclaimedCase{
		"An unclaimed effect-bearing kind": {api.NewCatalog([]api.Object{storage}), []string{"Machine"}, storage, nil},
		"An unclaimed managed service": {api.NewCatalog([]api.Object{proxy, managed(api.Proxy, "upstream", "external")}),
			nil, proxy, nil},
		"An unclaimed managed LoadBalancer": {api.NewCatalog([]api.Object{managed(api.LoadBalancer, "edge", "managed"), managed(api.LoadBalancer, "outer", "external")}),
			nil, managed(api.LoadBalancer, "edge", "managed"), nil},
		"A Machine to install with no capability":              {api.NewCatalog([]api.Object{bare, machine("ready", true)}), nil, bare, nil},
		"An enabled CustomPlaybook":                            {api.NewCatalog([]api.Object{tune, playbook("idle", false)}), nil, tune, nil},
		"A provided Machine's update with no capability":       {api.NewCatalog([]api.Object{updated, machine("ready", true)}), nil, updated, nil},
		"A provided Machine's registration with no capability": {api.NewCatalog([]api.Object{registered}), nil, registered, nil},
		"An unclaimed object of a claimed kind": {api.NewCatalog([]api.Object{storage}), []string{string(api.CephCluster)}, storage,
			func(api.Object) bool { return false }},
	}
	data, err := os.ReadFile(transitionSpec)
	if err != nil {
		t.Fatal(err)
	}
	rows := specTable(t, strings.Split(string(data), "\n"), "<!-- unclaimed objects -->", "Refusal", "Path", "Reason", "Remedy")
	var reasons []string
	for _, row := range rows {
		reasons = append(reasons, specCode(t, row[2]))
	}
	probes := []api.Object{bare, updated, registered, managed(api.LoadBalancer, "edge", "managed")}
	for _, kind := range []api.Kind{api.Proxy, api.DNSServer, api.NTPServer, api.Registry, api.ArtifactServer} {
		probes = append(probes, managed(kind, "service", "managed"))
	}
	for _, object := range probes {
		for _, predicate := range []func(api.Object) (string, bool){managedos.EffectBearing, infrastructureservices.EffectBearing} {
			reason, bears := predicate(object)
			if bears && !slices.Contains(reasons, reason) && !slices.Contains(reasons, strings.ReplaceAll(reason, string(object.Kind()), "<kind>")) {
				t.Errorf("the engine refuses %s with %q, which no table row names", object.Identity(), reason)
			}
		}
	}
	for _, row := range rows {
		name := row[0]
		test, found := cases[name]
		if !found {
			t.Errorf("the table row %q has no graph here that it refuses", name)
			continue
		}
		delete(cases, name)
		t.Run(name, func(t *testing.T) {
			expand := func(text string) string {
				return strings.NewReplacer("<kind>", string(test.object.Kind()), "<object>", test.object.Identity()).Replace(text)
			}
			want := []Refusal{RefusalOf(test.object, expand(specCode(t, row[2])), expand(specCode(t, row[3])))}
			claims := test.claims
			if claims == nil {
				claims = claimsKinds(test.claimed)
			}
			if got := Unrealizable(test.catalog, test.claimed, claims, domainEffects); !reflect.DeepEqual(got, want) {
				t.Fatalf("the engine refuses %+v, the table %+v", got, want)
			}
			if got := Unrealizable(test.catalog, []string{string(test.object.Kind())}, claimsKinds([]string{string(test.object.Kind())}), domainEffects); len(got) != 0 {
				t.Fatalf("a claimed kind is still refused: %+v", got)
			}
		})
	}
	for _, name := range slices.Sorted(maps.Keys(cases)) {
		t.Errorf("the table has no row %q", name)
	}
}
