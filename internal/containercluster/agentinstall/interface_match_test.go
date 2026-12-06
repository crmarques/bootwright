package agentinstall

import (
	"reflect"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/substrate"
)

func physicalWithLabelledNIC(label string, match bool) api.Catalog {
	objects := physicalCatalog().Objects()
	for index, object := range objects {
		if object.Kind() == api.Machine && object.Name() == "metal-01" {
			spec := object.Spec().
				WithPath(api.ListValue(api.MapValue(text("name", label), text("macAddress", "aa:bb:cc:dd:ee:01"))), "hardware", "nics")
			if match {
				spec = spec.WithPath(api.ListValue(api.MapValue(text("interface", "enp1s0"), text("nicRef", label))), "network", "interfaceMatches")
			}
			objects[index] = object.WithSpec(spec)
		}
	}
	return api.NewCatalog(objects)
}

func firstHost(t *testing.T, media MediaRequest) map[string]any {
	t.Helper()
	hosts, _ := media.AgentConfig["hosts"].([]any)
	host, _ := hosts[0].(map[string]any)
	return host
}

func TestAgentConfigNamesAnInterfaceByItsMatchedOperatingSystemName(t *testing.T) {
	identity, _, _ := onlyRequests(t, physicalWithLabelledNIC("enp1s0", true))
	bound, install, _ := onlyRequests(t, physicalWithLabelledNIC("nic0", true))
	want := []any{map[string]any{"name": "enp1s0", "macAddress": "aa:bb:cc:dd:ee:01"}}
	if got := firstHost(t, bound)["interfaces"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("hosts[0].interfaces = %#v, want %#v", got, want)
	}
	if !reflect.DeepEqual(firstHost(t, bound), firstHost(t, identity)) {
		t.Fatalf("a matched label changed the host entry:\n%#v\n%#v", firstHost(t, bound), firstHost(t, identity))
	}
	config, _ := firstHost(t, bound)["networkConfig"].(map[string]any)
	found := false
	for _, raw := range config["interfaces"].([]any) {
		if entry := raw.(map[string]any); entry["name"] == "enp1s0" {
			found = entry["mac-address"] == "aa:bb:cc:dd:ee:01"
		}
	}
	if !found {
		t.Fatalf("networkConfig does not carry the matched NIC's address on enp1s0: %#v", config)
	}
	// The pre-boot proof still names the hardware NIC by its authored label.
	if got := install.Nodes[0].Hardware.Interfaces; len(got) != 1 || got[0].Name != "nic0" || got[0].MACAddress != "aa:bb:cc:dd:ee:01" {
		t.Fatalf("hardware proof interfaces = %+v", got)
	}
}

func TestADefaultedIdentityMatchGivesTheSameHostEntryAsAnAuthoredOne(t *testing.T) {
	authored, _, _ := onlyRequests(t, physicalWithLabelledNIC("enp1s0", true))
	derived, _, _ := onlyRequests(t, physicalWithLabelledNIC("enp1s0", false))
	if !reflect.DeepEqual(firstHost(t, authored), firstHost(t, derived)) {
		t.Fatalf("authored and defaulted identity matches differ:\n%#v\n%#v", firstHost(t, authored), firstHost(t, derived))
	}
}

// A libvirt or KubeVirt Machine attaches a vNIC whose MAC the target derives;
// an authored mac-address nothing realizes would make the installer look for a
// device that does not exist.
func TestNetworkConfigCarriesTheRealizedMACOverAnAuthoredOne(t *testing.T) {
	interfaces := api.ListValue(api.MapValue(text("name", "enp1s0"), text("type", "ethernet"), text("mac-address", "02:00:00:00:00:ff")))
	inline := api.MapValue(field("nmstate", api.MapValue(field("interfaces", interfaces))))
	addresses := api.ListValue(api.MapValue(text("name", "ip"), text("interface", "enp1s0"), text("address", "198.51.100.21")))
	node := api.NewObject(api.Machine, "node", api.Value{}, api.MapValue(field("network", api.MapValue(field("inline", inline), field("addresses", addresses), text("installAddressRef", "ip")))))
	network, err := networkConfig(api.NewCatalog([]api.Object{labNetwork()}), node, []substrate.Interface{{Name: "enp1s0", MACAddress: "02:00:00:00:00:01"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := network["interfaces"].([]any)[0].(map[string]any)["mac-address"]; got != "02:00:00:00:00:01" {
		t.Fatalf("networkConfig enp1s0 mac-address = %v, want the realized 02:00:00:00:00:01", got)
	}
}

func TestAnOverrideAddedInterfaceReachesTheAgentConfig(t *testing.T) {
	catalog := singleNodeCatalog()
	objects := catalog.Objects()
	var bound api.Object
	for index, object := range objects {
		if object.Kind() == api.Machine && object.Name() == "sno-01" {
			added := api.MapValue(text("name", "enp2s0"), text("type", "ethernet"), text("state", "up"),
				field("ipv4", api.MapValue(field("enabled", api.BoolValue(true)))), field("ipv6", api.MapValue(field("enabled", api.BoolValue(false)))))
			spec := object.Spec().WithPath(api.MapValue(field("interfaces", api.ListValue(added))), "network", "overrides")
			addresses := append(spec.Get("network", "addresses").Items(), api.MapValue(text("name", "storage"), text("interface", "enp2s0"), text("address", "198.51.100.22")))
			spec = spec.WithPath(api.ListValue(addresses...), "network", "addresses")
			bound = object.WithSpec(spec.WithPath(api.ListValue(api.MapValue(text("name", "enp1s0")), api.MapValue(text("name", "enp2s0"))), "hardware", "nics"))
			objects[index] = bound
		}
	}
	catalog = api.NewCatalog(objects)
	interfaces := []substrate.Interface{{Name: "enp1s0", MACAddress: "02:00:00:00:00:01"}, {Name: "enp2s0", MACAddress: "02:00:00:00:00:02"}}
	network, err := networkConfig(catalog, bound, interfaces, nil)
	if err != nil {
		t.Fatalf("%v", diagnostics.Of(err))
	}
	declared := catalog.OfKind(api.OpenShiftCluster)[0]
	config, err := agentConfig(declared, []nodeProjection{{address: "198.51.100.21", interfaces: interfaces, machine: bound, name: "master-0", role: "controlPlane", network: network}}, nil)
	if err != nil {
		t.Fatalf("%v", diagnostics.Of(err))
	}
	host := config["hosts"].([]any)[0].(map[string]any)
	want := []any{map[string]any{"name": "enp1s0", "macAddress": "02:00:00:00:00:01"}, map[string]any{"name": "enp2s0", "macAddress": "02:00:00:00:00:02"}}
	if !reflect.DeepEqual(host["interfaces"], want) {
		t.Fatalf("hosts[0].interfaces = %#v, want %#v", host["interfaces"], want)
	}
	found := false
	for _, raw := range host["networkConfig"].(map[string]any)["interfaces"].([]any) {
		if entry := raw.(map[string]any); entry["name"] == "enp2s0" {
			found = entry["mac-address"] == "02:00:00:00:00:02"
		}
	}
	if !found {
		t.Fatalf("networkConfig does not carry the override-added enp2s0 with its MAC address: %#v", host["networkConfig"])
	}
	matchesGolden(t, "install-agentconfig-override-interface", []byte(encoded(t, config)), false)
}
