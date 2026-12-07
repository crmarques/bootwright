package addressclaims

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func record(fields ...any) api.Value {
	var entries []api.FieldValue
	for i := 0; i < len(fields); i += 2 {
		var value api.Value
		switch field := fields[i+1].(type) {
		case api.Value:
			value = field
		case string:
			value = api.StringValue(field)
		case bool:
			value = api.BoolValue(field)
		}
		entries = append(entries, api.FieldValue{Name: fields[i].(string), Value: value})
	}
	return api.MapValue(entries...)
}

func object(kind api.Kind, name string, spec api.Value) api.Object {
	return api.NewObject(kind, name, api.Value{}, spec)
}

func machineWithContact(name, site, address string) api.Object {
	return object(api.Machine, name, record("site", site, "network", record("addresses",
		api.ListValue(record("name", "primary", "address", "198.51.100.2"), record("name", "other", "address", address)))))
}

func vip(address string) api.Object {
	return object(api.CephCluster, "storage", record("services",
		api.ListValue(record("service_type", "ingress", "spec", record("virtual_ip", address)))))
}

func balancer(address string) api.Object {
	return object(api.LoadBalancer, "front", record("bindAddresses", api.ListValue(record("name", "vip", "address", address))))
}

func pools(name, cluster, raw string) api.Object {
	return object(api.ClusterAddonBinding, name, record("clusterRef", cluster, "packages", record("metallb",
		record("pools", api.ListValue(record("name", "service", "addresses", api.StringList(raw)))))))
}

func newCluster(name, address, source, node string) api.Object {
	endpoint := record("address", address, "source", record("type", source, "loadBalancerRef", "front", "bindAddressRef", "vip"))
	return object(api.OpenShiftCluster, name, record(
		"nodes", api.ListValue(record("machineRef", node)),
		"install", record("endpoints", record("api", endpoint, "api-int", endpoint)),
	))
}

func isolated(name, site, forward string) api.Object {
	return object(api.Network, name, record("provided", false, "sites", api.StringList(site),
		"ipv4", record("cidr", "192.0.2.0/24"), "libvirt", record("forward", forward)))
}

func allIssues(objects ...api.Object) []api.Issue {
	catalog := api.NewCatalog(objects)
	var issues []api.Issue
	for _, o := range objects {
		issues = append(issues, Validate(o, catalog)...)
	}
	return issues
}

func TestAddressClaimsRefuse(t *testing.T) {
	for _, tc := range []struct {
		name    string
		objects []api.Object
		field   string
		other   string
	}{
		{"Ceph on load balancer", []api.Object{vip("192.0.2.5/24"), balancer("192.0.2.5")}, "$.spec.bindAddresses[0].address", "CephCluster/storage"},
		{"non-install addresses", []api.Object{machineWithContact("first", "", "192.0.2.5"), machineWithContact("second", "", "192.0.2.5")}, "$.spec.network.addresses[1].address", "Machine/first"},
		{"pool range overlaps CIDR", []api.Object{pools("a", "first", "192.0.2.16/29"), pools("b", "other", "192.0.2.22-192.0.2.25")}, "$.spec.packages.metallb.pools[0].addresses[0]", "ClusterAddonBinding/a"},
		{"pool CIDR overlaps range", []api.Object{pools("b", "first", "192.0.2.16/29"), pools("a", "other", "192.0.2.22-192.0.2.25")}, "$.spec.packages.metallb.pools[0].addresses[0]", "ClusterAddonBinding/a"},
		{"pool contains Ceph", []api.Object{vip("192.0.2.21/24"), pools("a", "first", "192.0.2.16/29")}, "$.spec.packages.metallb.pools[0].addresses[0]", "CephCluster/storage"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issues := allIssues(tc.objects...)
			slices.Reverse(tc.objects)
			if reversed := allIssues(tc.objects...); !slices.Equal(issues, reversed) {
				t.Fatalf("source order changed claims: %v vs %v", issues, reversed)
			}
			count := 0
			for _, issue := range issues {
				if issue.Code == "api.invariant" && issue.Field == tc.field && strings.Contains(issue.Message, "also held by "+tc.other+" at spec.") {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("want one claim diagnostic for %s, got %v", tc.field, issues)
			}
		})
	}
}

func TestAddressClaimsAdmit(t *testing.T) {
	host := machineWithContact("host", "", "192.0.2.5")
	service := object(api.ArtifactServer, "repo", record("management", "managed", "machineRef", "host",
		"bindAddress", "192.0.2.5", "endpoints", api.ListValue(record("addressRef", "other"))))
	wildcard := object(api.Proxy, "wildcard", record("management", "managed", "bindAddress", "0.0.0.0"))
	route := record("routes", record("config", api.ListValue(record("next-hop-address", "192.0.2.1"))))
	config := object(api.NetworkConfig, "routes", record("nmstate", route))
	withRoute := object(api.Machine, "guest", record("network", record("overrides", route)))
	router := object(api.Machine, "router", record("network", record("addresses", api.ListValue(record("address", "192.0.2.1")))))
	for _, tc := range []struct {
		name    string
		objects []api.Object
	}{
		{"service and its host", []api.Object{host, service}},
		{"wildcard bind", []api.Object{host, wildcard}},
		{"route gateway sharing", []api.Object{config, withRoute, router}},
		{"external endpoint as gateway", []api.Object{config, newCluster("a", "192.0.2.1", "external", "")}},
		{"cluster slots", []api.Object{newCluster("a", "192.0.2.5", "installer", "")}},
		{"single node source", []api.Object{newCluster("a", "192.0.2.5", "node", "host"), host}},
		{"selected bind", []api.Object{newCluster("a", "192.0.2.5", "loadBalancer", ""), balancer("192.0.2.5")}},
		{"two isolated networks", []api.Object{isolated("east", "east", "none"), isolated("west", "west", "nat"),
			isolatedMachine("one", "east"), isolatedMachine("two", "west")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if issues := allIssues(tc.objects...); len(issues) != 0 {
				t.Fatal(issues)
			}
		})
	}
}

func TestAddressClaimsRequireProofOfSharedHost(t *testing.T) {
	address := "192.0.2.5"
	managed := record("management", "managed", "machineRef", "host", "bindAddress", address)
	dns := object(api.DNSServer, "local", managed)
	ntp := object(api.NTPServer, "local", managed)
	ready := object(api.Machine, "host", record("os", record("provided", record())))
	unready := object(api.Machine, "host", record())
	advertised := object(api.Registry, "image", record("management", "managed", "machineRef", "host",
		"endpoints", api.ListValue(record("address", address))))
	provider := object(api.InfraProvider, "provider", record("libvirt", record("machineRef", "host")))
	bridge := object(api.Network, "gateway", record("provided", false, "ipv4", record("cidr", "192.0.2.0/24"),
		"libvirt", record("providerRef", "provider", "hostAddress", address)))
	for _, tc := range []struct {
		name    string
		objects []api.Object
		want    int
	}{
		{"explicit binds on provided host", []api.Object{ready, dns, ntp}, 0},
		{"explicit binds need proof on other hosts", []api.Object{unready, dns, ntp}, 1},
		{"advertised literal alone does not prove bind", []api.Object{ready, dns, advertised}, 1},
		{"bridge owns its host address", []api.Object{unready, provider, bridge, dns, ntp}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if issues := allIssues(tc.objects...); len(issues) != tc.want {
				t.Fatalf("want %d issues, got %v", tc.want, issues)
			}
		})
	}
}

func isolatedMachine(name, site string) api.Object {
	return object(api.Machine, name, record("site", site, "network",
		record("addresses", api.ListValue(record("name", "install", "interface", "eth0", "address", "192.0.2.5")))))
}

func TestAddressEquivalence(t *testing.T) {
	machineClaim := isolatedMachine("host", "")
	vipClaim := vip("192.0.2.5/24")
	smbClaim := object(api.CephSMBResource, "smb", record("native",
		record("public_addrs", api.ListValue(record("address", "192.0.2.5/24")))))
	networkClaim := object(api.Network, "gateway", record("provided", false, "ipv4", record("cidr", "192.0.2.0/24"),
		"libvirt", record("hostAddress", "192.0.2.5")))
	bmcClaim := object(api.InfraProvider, "provider", record("libvirt", record("bmcEmulation", record("bindAddress", "192.0.2.5"))))
	nextHopClaim := object(api.NetworkConfig, "router", record("nmstate",
		record("routes", record("config", api.ListValue(record("next-hop-address", "192.0.2.5"))))))
	installer := newCluster("cluster", "192.0.2.5", "installer", "")
	endpointClaims := []api.Object{machineClaim, vipClaim, smbClaim, networkClaim, bmcClaim, nextHopClaim,
		balancer("192.0.2.5"), newCluster("other", "192.0.2.5", "external", "")}
	for _, kind := range []api.Kind{api.DNSServer, api.NTPServer, api.Proxy, api.ArtifactServer, api.Registry} {
		endpointClaims = append(endpointClaims, object(kind, "managed", record("management", "managed", "bindAddress", "192.0.2.5")))
		endpointClaims = append(endpointClaims, object(kind, "referenced", record("management", "managed", "machineRef",
			"host", "endpoints", api.ListValue(record("addressRef", "install")))))
	}
	for _, other := range endpointClaims {
		t.Run(other.Identity(), func(t *testing.T) {
			issues := allIssues(installer, machineClaim, other)
			if !slices.ContainsFunc(issues, func(i api.Issue) bool {
				return strings.Contains(i.Message, installer.Identity()+" at spec.") &&
					strings.Contains(i.Message, other.Identity()+" at spec.")
			}) {
				t.Fatalf("previous endpoint holder no longer conflicts: %v", issues)
			}
		})
	}
	for _, pair := range [][2]api.Object{
		{machineClaim, vipClaim},
		{machineClaim, smbClaim},
		{machineClaim, isolatedMachine("another-install", "")},
	} {
		if issues := allIssues(pair[0], pair[1]); len(issues) != 1 {
			t.Fatalf("previous conflict between %s and %s: %v", pair[0].Identity(), pair[1].Identity(), issues)
		}
	}
}
