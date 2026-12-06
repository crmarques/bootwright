package lifecycle

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestProvedListenerFieldsCoverOnlyRetainedFrozenValues(t *testing.T) {
	catalog := func(port string) api.Catalog {
		listener := api.MapValue(field("name", api.StringValue("http")), field("port", api.IntegerValue(port)),
			field("protocol", api.StringValue("http")))
		object := api.NewObject(api.ArtifactServer, "assets", api.Value{}, api.MapValue(field("listeners", api.ListValue(listener))))
		return api.NewCatalog([]api.Object{object})
	}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: string(api.ArtifactServer), Object: "assets"}}
	rows := []FieldCoverage{
		{Kind: api.ArtifactServer, Path: "spec.listeners[].port", Class: CoverageProved, EveryEntry: true},
		{Kind: api.ArtifactServer, Path: "spec.listeners[].protocol", Class: CoverageProved, EveryEntry: true},
	}
	selected := retainedProofPaths(rows, block, catalog("8443"), catalog("9443"))
	if len(selected) != 0 {
		t.Fatalf("the listener proof carried across a changed socket: %v", selected)
	}
	selected = retainedProofPaths(rows, block, catalog("8443"), catalog("8443"))
	if len(selected) != 2 || !selected["spec.listeners[http].protocol"] || !selected["spec.listeners[http].port"] {
		t.Fatalf("the retained listener proof reported %v", selected)
	}
}

func TestProvedBindAddressRequiresANonWildcardAddress(t *testing.T) {
	for address, want := range map[string]bool{"192.0.2.1": true, "0.0.0.0": false, "::": false, "": false} {
		block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: string(api.Proxy), Object: "proxy"}}
		rows := []FieldCoverage{{Kind: api.Proxy, Path: "spec.bindAddress", Class: CoverageProved, ExplicitAddress: true}}
		object := api.NewObject(api.Proxy, "proxy", api.Value{}, api.MapValue(field("bindAddress", api.StringValue(address))))
		catalog := api.NewCatalog([]api.Object{object})
		if seen := retainedProofPaths(rows, block, catalog, catalog)["spec.bindAddress"]; seen != want {
			t.Fatalf("address %q proof = %t, want %t", address, seen, want)
		}
	}
}

func TestAProvedNameCoversEachRetainedMemberOfItsFrozenList(t *testing.T) {
	catalog := func(names ...string) api.Catalog {
		var nodes []api.Value
		for _, name := range names {
			nodes = append(nodes, api.MapValue(field("name", api.StringValue(name))))
		}
		spec := api.MapValue(field("nodes", api.ListValue(nodes...)))
		return api.NewCatalog([]api.Object{api.NewObject(api.OpenShiftCluster, "cluster", api.Value{}, spec)})
	}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: string(api.OpenShiftCluster), Object: "cluster"}}
	rows := []FieldCoverage{{Kind: api.OpenShiftCluster, Path: "spec.nodes[].name", Class: CoverageProved}}
	selected := retainedProofPaths(rows, block, catalog("alpha", "bravo"), catalog("bravo", "alpha", "charlie"))
	if len(selected) != 2 || !selected["spec.nodes[alpha].name"] || !selected["spec.nodes[bravo].name"] {
		t.Fatalf("the frozen membership proof covered %v", selected)
	}
}

func TestNotComparedFieldsNameTheirClassAndReason(t *testing.T) {
	network := api.NewObject(api.Network, "fixture", api.Value{}, api.MapValue(
		text("description", "observation fixture"), field("mtu", api.IntegerValue("1500")), field("vlan", api.IntegerValue("24")),
	))
	reading := blockReading{
		state: sidePresent, identity: network.Identity(), owner: "apply-one",
		provedPaths: map[string]bool{"spec.vlan": true}, coverage: []FieldCoverage{
			{Kind: api.Network, Path: "spec.mtu", Class: CoverageUnobserved, Reason: "no projected bridge configuration"},
			{Kind: api.Network, Path: "spec.vlan", Class: CoverageProved, Check: "fixture-proof"},
		},
	}
	paths := []string{"spec.description", "spec.mtu", "spec.vlan"}
	want := []NotComparedField{
		{Path: "spec.description", Class: CoverageInert, Reason: "the API declares this field inert"},
		{Path: "spec.mtu", Class: CoverageUnobserved, Reason: "no projected bridge configuration"},
	}
	if got := uncomparedFields(network, paths, []blockReading{reading}); !slices.Equal(got, want) {
		t.Fatalf("not compared = %+v, want %+v", got, want)
	}
}

func TestOnlyTheFrozenCompletedInstallationProvesItsSelectedAddress(t *testing.T) {
	machine := func(selected, firstAddress string) api.Object {
		addresses := api.ListValue(
			api.MapValue(text("name", "primary"), text("address", firstAddress)),
			api.MapValue(text("name", "secondary"), text("address", "192.0.2.22")),
		)
		return api.NewObject(api.Machine, "fixture", api.Value{}, api.MapValue(field("network", api.MapValue(
			text("installAddressRef", selected), field("addresses", addresses),
		))))
	}
	original := machine("primary", "192.0.2.21")
	applied := machine("secondary", "192.0.2.21")
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Kind: string(api.Machine), Object: original.Name()}}
	rows := []FieldCoverage{{
		Kind: api.Machine, Path: "spec.network.addresses[].address", Class: CoverageProved,
		SelectedBy: "spec.network.installAddressRef", Check: "install.evidence-invalid",
	}}
	originalInput := api.NewCatalog([]api.Object{original})
	appliedInput := api.NewCatalog([]api.Object{applied})
	selected := retainedProofPaths(rows, block, originalInput, appliedInput)
	if len(selected) != 1 || !selected["spec.network.addresses[primary].address"] {
		t.Fatalf("selected proof = %v, want the frozen primary IP", selected)
	}
	changedInput := api.NewCatalog([]api.Object{machine("secondary", "192.0.2.23")})
	if selected := retainedProofPaths(rows, block, originalInput, changedInput); len(selected) != 0 {
		t.Fatalf("a changed current IP inherited proof: %v", selected)
	}
	paths := []string{"spec.network.addresses[primary].address", "spec.network.addresses[secondary].address", "spec.network.installAddressRef"}
	for _, test := range []struct {
		name, state, identity, owner string
		absent                       string
	}{
		{"the completed owner reads live", sidePresent, original.Identity(), "apply-one", paths[0]},
		{"an incomplete read", sidePartial, original.Identity(), "apply-one", ""},
		{"a different Machine", sidePresent, "Machine/other", "apply-one", ""},
		{"a record without a live owner", sidePresent, original.Identity(), "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			reading := blockReading{state: test.state, identity: test.identity, owner: test.owner, coverage: rows}
			if test.state == sidePresent && test.owner != "" {
				reading.provedPaths = selected
			}
			got := uncomparedFields(applied, slices.Clone(paths), []blockReading{reading})
			if test.state == sidePartial && !slices.Contains(got, NotComparedField{
				Path: paths[0], Class: CoverageUnobserved, Reason: "the observation did not prove this field",
			}) {
				t.Fatalf("the incomplete selected IP reads %+v", got)
			}
			want := slices.DeleteFunc(slices.Clone(paths), func(path string) bool { return path == test.absent })
			if got := notComparedPaths(RealSide{NotCompared: got}); !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
				t.Fatalf("not compared = %v, want %v", got, want)
			}
		})
	}
}

func TestABareMetalSetProofDoesNotProveNICNames(t *testing.T) {
	nics := api.ListValue(
		api.MapValue(text("name", "left"), text("macAddress", "02:00:00:00:00:01")),
		api.MapValue(text("name", "right"), text("macAddress", "02:00:00:00:00:02")),
	)
	machine := api.NewObject(api.Machine, "fixture", api.Value{}, api.MapValue(field("hardware", api.MapValue(field("nics", nics)))))
	reading := blockReading{state: sidePresent, identity: machine.Identity(), owner: "apply-one", coverage: []FieldCoverage{{
		Kind: api.Machine, Path: "spec.hardware.nics[].macAddress", Class: CoverageProved, Check: "baremetal.inventory-mismatch", WholeSet: true,
	}}}
	paths := []string{"spec.hardware.nics[left].macAddress", "spec.hardware.nics[right].macAddress"}
	fields := uncomparedFields(machine, paths, []blockReading{reading})
	if len(fields) != len(paths) {
		t.Fatalf("set proof suppressed individual NIC coverage: %+v", fields)
	}
	for i, path := range paths {
		want := NotComparedField{Path: path, Class: CoverageUnobserved, Reason: "the presence check compares the set without matching individual entries"}
		if fields[i] != want {
			t.Fatalf("NIC %s reads %+v, want %+v", path, fields[i], want)
		}
	}
}

func TestAnAttributedHolderPatchIsNotAnUncomparedField(t *testing.T) {
	machine := api.NewObject(api.Machine, "fixture", api.Value{}, api.MapValue(
		text("site", "site-a"), field("os", api.MapValue(field("install", api.MapValue(text("profileRef", "rhel"))))),
	))
	fields := uncomparedAppliedFields(machine, nil, []holderPatch{{field: "spec.os.install.profileRef", name: "rhel-fixture"}})
	if paths := notComparedPaths(RealSide{NotCompared: fields}); !slices.Equal(paths, []string{"spec.site"}) {
		t.Fatalf("an attributed profile reference is listed as not compared: %v", paths)
	}
}
