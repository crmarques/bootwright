package openshift_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/addons"
	addonpackages "github.com/crmarques/bootwright/internal/addons/packages"
	"github.com/crmarques/bootwright/internal/containercluster/openshift"
	"github.com/crmarques/bootwright/internal/desiredstate/addressclaims"
)

func TestEndpointOwnershipAcrossCatalog(t *testing.T) {
	cluster, catalog := openshift.EndpointTestFixture("libvirt", 3, false)
	endpoint := openshift.TestMap("address", "192.0.2.2", "source", openshift.TestMap("type", "external"))
	cases := []struct {
		name   string
		holder api.Object
		field  string
	}{
		{"cluster", openshift.TestObject(api.OpenShiftCluster, "other", openshift.TestMap("install", openshift.TestMap("endpoints", openshift.TestMap("api", endpoint)))), "spec.install.endpoints.api.address"},
		{"machine", openshift.TestObject(api.Machine, "other", openshift.TestMap("network", openshift.TestMap("addresses", openshift.TestList(openshift.TestMap("address", "192.0.2.2"))))), "spec.network.addresses[0].address"},
		{"network host", openshift.TestManagedNetwork("other", "lab", "192.0.2.2/24", "virbr-other"), "spec.libvirt.hostAddress"},
		{"BMC", openshift.TestObject(api.InfraProvider, "other", openshift.TestMap("libvirt", openshift.TestMap("bmcEmulation", openshift.TestMap("bindAddress", "192.0.2.2")))), "spec.libvirt.bmcEmulation.bindAddress"},
		{"load balancer", openshift.TestObject(api.LoadBalancer, "other", openshift.TestMap("bindAddresses", openshift.TestList(openshift.TestMap("address", "192.0.2.2")))), "spec.bindAddresses[0].address"},
	}
	for _, kind := range []api.Kind{api.DNSServer, api.NTPServer, api.Proxy, api.ArtifactServer, api.Registry} {
		cases = append(cases, struct {
			name   string
			holder api.Object
			field  string
		}{string(kind) + " bind", openshift.TestObject(kind, "other", openshift.TestMap("management", "managed", "bindAddress", "192.0.2.2")), "spec.bindAddress"})
		cases = append(cases, struct {
			name   string
			holder api.Object
			field  string
		}{string(kind) + " endpoint", openshift.TestObject(kind, "other", openshift.TestMap("management", "managed", "machineRef", "service-host", "endpoints", openshift.TestList(openshift.TestMap("addressRef", "service")))), "spec.endpoints[0].addressRef"})
	}
	host := openshift.TestObject(api.Machine, "service-host", openshift.TestMap("network", openshift.TestMap("addresses", openshift.TestList(openshift.TestMap("name", "service", "address", "192.0.2.2")))))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cluster := cluster.WithSpec(cluster.Spec().WithPath(endpoint, "install", "endpoints", "api"))
			c := api.NewCatalog(append(catalog.Objects(), tc.holder, host, cluster))
			issues := append(addressclaims.Validate(cluster, c), addressclaims.Validate(tc.holder, c)...)
			found := false
			for _, issue := range issues {
				if strings.Contains(issue.Message, tc.holder.Identity()) && strings.Contains(issue.Message, tc.field) && strings.Contains(issue.Message, cluster.Identity()+" at spec.install.endpoints.api.address") {
					found = true
				}
			}
			if !found {
				t.Fatalf("holder not named: %+v", issues)
			}
		})
	}
}

func TestEndpointOwnershipExceptions(t *testing.T) {
	cluster, catalog := openshift.EndpointTestFixture("libvirt", 1, false)
	cluster, _ = openshift.Normalize(cluster, catalog)
	catalog = api.NewCatalog(append(catalog.Objects(), cluster, openshift.TestObject(api.Proxy, "wildcard", openshift.TestMap("management", "managed", "bindAddress", "0.0.0.0"))))
	if issues := append(openshift.TestValidateEndpoints(cluster, catalog), addressclaims.Validate(cluster, catalog)...); len(issues) != 0 {
		t.Fatal(issues)
	}
	cluster, catalog = openshift.EndpointTestFixture("libvirt", 3, false)
	cluster, _ = openshift.Normalize(cluster, catalog)
	catalog = api.NewCatalog(append(catalog.Objects(), cluster))
	if issues := append(openshift.TestValidateEndpoints(cluster, catalog), addressclaims.Validate(cluster, catalog)...); len(issues) != 0 {
		t.Fatal(issues)
	}
}

func TestInstallerEndpointPlatformOwnership(t *testing.T) {
	for _, source := range []string{"installer", "external", "loadBalancer"} {
		t.Run(source, func(t *testing.T) {
			cluster, catalog := openshift.EndpointTestFixture("libvirt", 3, false)
			for _, slot := range []string{"api", "ingress"} {
				cluster = cluster.WithSpec(cluster.Spec().WithPath(openshift.TestMap("type", source), "install", "endpoints", slot, "source"))
			}
			cluster, _ = openshift.Normalize(cluster, catalog)
			want := "none"
			if source == "installer" {
				want = "baremetal"
			}
			if got := openshift.Platform(cluster.Spec()); got != want {
				t.Fatalf("platform %s, want %s", got, want)
			}
		})
	}
	cluster, catalog := openshift.EndpointTestFixture("libvirt", 3, false)
	cluster = cluster.WithSpec(cluster.Spec().WithPath(openshift.TestMap("type", "installer"), "install", "endpoints", "api", "source"))
	cluster, _ = openshift.Normalize(cluster, catalog)
	if issues := openshift.TestValidateEndpoints(cluster, catalog); !openshift.TestHasField(issues, "$.spec.install.endpoints") || !openshift.TestHasField(issues, "$.spec.install.endpoints.ingress.source.type") {
		t.Fatal(issues)
	}
	for _, slot := range []string{"api-int", "ingress"} {
		bad := cluster.WithSpec(cluster.Spec().WithPath(api.StringValue("192.0.2.4"), "install", "endpoints", "api-int", "address"))
		if slot == "ingress" {
			bad = cluster.WithSpec(cluster.Spec().WithPath(api.StringValue("192.0.2.2"), "install", "endpoints", "ingress", "address"))
		}
		if issues := openshift.TestValidateEndpoints(bad, catalog); !openshift.TestHasField(issues, "$.spec.install.endpoints."+slot+".address") {
			t.Fatal(issues)
		}
	}
}

func TestASelectedLoadBalancerAddressBelongsToOneCluster(t *testing.T) {
	cluster, catalog := openshift.EndpointTestFixture("libvirt", 3, false)
	lb := openshift.TestObject(api.LoadBalancer, "lb", openshift.TestMap("bindAddresses", openshift.TestList(openshift.TestMap("name", "vip", "address", "192.0.2.2"))))
	for _, slot := range openshift.TestEndpointSlots {
		cluster = cluster.WithSpec(cluster.Spec().WithPath(openshift.TestMap("source", openshift.TestMap("type", "loadBalancer", "loadBalancerRef", "lb", "bindAddressRef", "vip")), "install", "endpoints", slot))
	}
	catalog = api.NewCatalog(append(catalog.Objects(), lb))
	cluster, _ = openshift.Normalize(cluster, catalog)
	if issues := append(openshift.TestValidateEndpoints(cluster, catalog), addressclaims.Validate(cluster, catalog)...); len(issues) != 0 {
		t.Fatal(issues)
	}
	other := openshift.TestObject(api.OpenShiftCluster, "other", cluster.Spec())
	catalog = api.NewCatalog(append(catalog.Objects(), cluster, other))
	issues := addressclaims.Validate(other, catalog)
	if !openshift.TestHasIssue(issues, "$.spec.install.endpoints.api.source", cluster.Identity()) {
		t.Fatal(issues)
	}
}

func TestAuthoredBaremetalRefusesExternalEndpoints(t *testing.T) {
	cluster, catalog := openshift.EndpointTestFixture("libvirt", 3, false)
	cluster = cluster.WithSpec(cluster.Spec().WithPath(openshift.TestMap("baremetal", openshift.TestMap()), "install", "platform"))
	cluster, _ = openshift.Normalize(cluster, catalog)
	for _, slot := range openshift.TestEndpointSlots {
		if issues := openshift.TestValidateEndpoints(cluster, catalog); !openshift.TestHasField(issues, "$.spec.install.endpoints."+slot+".source.type") {
			t.Fatal(issues)
		}
	}
}

// A route's next hop is an address some device outside the cluster answers:
// it collides with a VIP the installer's holders must answer, but an external
// or load-balanced endpoint may be served by the nodes' own gateway device.
func TestARouteNextHopCollidesOnlyWithAnInstallerVIP(t *testing.T) {
	cluster, catalog := openshift.EndpointTestFixture("libvirt", 3, false)
	route := openshift.TestList(openshift.TestMap("destination", "0.0.0.0/0", "next-hop-address", "192.0.2.2"))
	c := api.NewCatalog(append(catalog.Objects(), openshift.TestObject(api.NetworkConfig, "routed", openshift.TestMap("nmstate", openshift.TestMap("routes", openshift.TestMap("config", route)))),
		openshift.TestObject(api.Machine, "inline-router", openshift.TestMap("network", openshift.TestMap("inline", openshift.TestMap("nmstate", openshift.TestMap("routes", openshift.TestMap("config", route))))))))
	cluster = cluster.WithSpec(cluster.Spec().WithPath(openshift.TestMap("address", "192.0.2.2"), "install", "endpoints", "api"))
	issues := addressclaims.Validate(cluster, c)
	if len(issues) != 2 || !strings.Contains(issues[0].Message, "Machine/inline-router at spec.network.inline.nmstate.routes.config[0].next-hop-address") ||
		!strings.Contains(issues[1].Message, "NetworkConfig/routed at spec.nmstate.routes.config[0].next-hop-address") {
		t.Fatalf("an installer VIP equal to a next hop: %+v", issues)
	}
	for _, source := range []api.Value{openshift.TestMap("type", "external"), openshift.TestMap("type", "loadBalancer", "loadBalancerRef", "edge")} {
		cluster = cluster.WithSpec(cluster.Spec().WithPath(source, "install", "endpoints", "api", "source"))
		if issues := addressclaims.Validate(cluster, c); len(issues) != 0 {
			t.Fatalf("a %s endpoint on the gateway device was refused: %+v", source.Get("type").Text(), issues)
		}
	}
}

func TestAnEndpointEqualToACephOrSMBClaimRefuses(t *testing.T) {
	o, c := openshift.EndpointTestFixture("libvirt", 3, false)
	o, _ = openshift.Normalize(o, c)
	for name, holder := range map[string]api.Object{
		"CephCluster/storage": openshift.TestObject(api.CephCluster, "storage", openshift.TestMap("services", openshift.TestList(openshift.TestMap("service_type", "ingress", "spec", openshift.TestMap("virtual_ip", "192.0.2.2/24"))))),
		"CephSMBResource/smb": openshift.TestObject(api.CephSMBResource, "smb", openshift.TestMap("native", openshift.TestMap("public_addrs", openshift.TestList(openshift.TestMap("address", "192.0.2.2/24"))))),
	} {
		t.Run(name, func(t *testing.T) {
			catalog := api.NewCatalog(append(c.Objects(), holder))
			if !openshift.TestHasIssue(addressclaims.Validate(o, catalog), "$.spec.install.endpoints.api.address", "also held by "+name) {
				t.Fatal("an endpoint equal to another claim admitted")
			}
		})
	}
}

func TestMetalLBRefusesCephVirtualAddresses(t *testing.T) {
	for _, service := range []string{"ingress", "nfs", "mgmt-gateway"} {
		for _, raw := range []string{"192.0.2.130", "192.0.2.130/24"} {
			t.Run(service+"/"+raw, func(t *testing.T) {
				cluster, catalog := openshift.EndpointTestFixture("libvirt", 1, false)
				cluster, _ = openshift.Normalize(cluster, catalog)
				ceph := openshift.TestObject(api.CephCluster, "storage", openshift.TestMap("services", openshift.TestList(openshift.TestMap("service_type", service, "spec", openshift.TestMap("virtual_ip", raw)))))
				binding := openshift.TestObject(api.ClusterAddonBinding, "load-balancer", openshift.TestMap("clusterRef", cluster.Name(), "packages", openshift.TestMap("metallb", openshift.TestMap("subscription", openshift.TestMap("channel", "stable", "startingCSV", "metallb.v1"), "pools", openshift.TestList(openshift.TestMap("name", "services", "addresses", api.StringList("192.0.2.128-192.0.2.135")))))))
				registry := addonpackages.Builtin()
				binding, _ = addons.NormalizePackages(binding, registry)
				objects := append(catalog.Objects(), cluster, ceph, binding)
				effective := api.NewCatalog(objects)
				facts := openshift.AddonFacts(effective, cluster.Name())
				issues := addressclaims.Validate(binding, effective)
				if !slices.ContainsFunc(issues, func(issue api.Issue) bool {
					return strings.Contains(issue.Message, "192.0.2.130") && strings.Contains(issue.Message, "also held by CephCluster/storage")
				}) {
					t.Fatalf("pool overlaps Ceph VIP without refusal: %+v", issues)
				}
				slices.Reverse(objects)
				if got := openshift.AddonFacts(api.NewCatalog(objects), cluster.Name()); !reflect.DeepEqual(got, facts) {
					t.Fatal("catalog order changed held addresses")
				}
			})
		}
	}
}
