package openshift

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/addressclaims"
)

func TestEndpointOwnershipAcrossCatalog(t *testing.T) {
	cluster, catalog := fixture("libvirt", 3, false)
	endpoint := m("address", "192.0.2.2", "source", m("type", "external"))
	cases := []struct {
		name   string
		holder api.Object
		field  string
	}{
		{"cluster", obj(api.OpenShiftCluster, "other", m("install", m("endpoints", m("api", endpoint)))), "spec.install.endpoints.api.address"},
		{"machine", obj(api.Machine, "other", m("network", m("addresses", list(m("address", "192.0.2.2"))))), "spec.network.addresses[0].address"},
		{"network host", managedNetwork("other", "lab", "192.0.2.2/24", "virbr-other"), "spec.libvirt.hostAddress"},
		{"BMC", obj(api.InfraProvider, "other", m("libvirt", m("bmcEmulation", m("bindAddress", "192.0.2.2")))), "spec.libvirt.bmcEmulation.bindAddress"},
		{"load balancer", obj(api.LoadBalancer, "other", m("bindAddresses", list(m("address", "192.0.2.2")))), "spec.bindAddresses[0].address"},
	}
	for _, kind := range []api.Kind{api.DNSServer, api.NTPServer, api.Proxy, api.ArtifactServer, api.Registry} {
		cases = append(cases, struct {
			name   string
			holder api.Object
			field  string
		}{string(kind) + " bind", obj(kind, "other", m("management", "managed", "bindAddress", "192.0.2.2")), "spec.bindAddress"})
		cases = append(cases, struct {
			name   string
			holder api.Object
			field  string
		}{string(kind) + " endpoint", obj(kind, "other", m("management", "managed", "machineRef", "service-host", "endpoints", list(m("addressRef", "service")))), "spec.endpoints[0].addressRef"})
	}
	host := obj(api.Machine, "service-host", m("network", m("addresses", list(m("name", "service", "address", "192.0.2.2")))))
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
	cluster, catalog := fixture("libvirt", 1, false)
	cluster, _ = Normalize(cluster, catalog)
	catalog = api.NewCatalog(append(catalog.Objects(), cluster, obj(api.Proxy, "wildcard", m("management", "managed", "bindAddress", "0.0.0.0"))))
	if issues := append(validateEndpoints(cluster, catalog), addressclaims.Validate(cluster, catalog)...); len(issues) != 0 {
		t.Fatal(issues)
	}
	cluster, catalog = fixture("libvirt", 3, false)
	cluster, _ = Normalize(cluster, catalog)
	catalog = api.NewCatalog(append(catalog.Objects(), cluster))
	if issues := append(validateEndpoints(cluster, catalog), addressclaims.Validate(cluster, catalog)...); len(issues) != 0 {
		t.Fatal(issues)
	}
}

func TestInstallerEndpointPlatformOwnership(t *testing.T) {
	for _, source := range []string{"installer", "external", "loadBalancer"} {
		t.Run(source, func(t *testing.T) {
			cluster, catalog := fixture("libvirt", 3, false)
			for _, slot := range []string{"api", "ingress"} {
				cluster = cluster.WithSpec(cluster.Spec().WithPath(m("type", source), "install", "endpoints", slot, "source"))
			}
			cluster, _ = Normalize(cluster, catalog)
			want := "none"
			if source == "installer" {
				want = "baremetal"
			}
			if got := Platform(cluster.Spec()); got != want {
				t.Fatalf("platform %s, want %s", got, want)
			}
		})
	}
	cluster, catalog := fixture("libvirt", 3, false)
	cluster = cluster.WithSpec(cluster.Spec().WithPath(m("type", "installer"), "install", "endpoints", "api", "source"))
	cluster, _ = Normalize(cluster, catalog)
	if issues := validateEndpoints(cluster, catalog); !hasField(issues, "$.spec.install.endpoints") || !hasField(issues, "$.spec.install.endpoints.ingress.source.type") {
		t.Fatal(issues)
	}
	for _, slot := range []string{"api-int", "ingress"} {
		bad := cluster.WithSpec(cluster.Spec().WithPath(api.StringValue("192.0.2.4"), "install", "endpoints", "api-int", "address"))
		if slot == "ingress" {
			bad = cluster.WithSpec(cluster.Spec().WithPath(api.StringValue("192.0.2.2"), "install", "endpoints", "ingress", "address"))
		}
		if issues := validateEndpoints(bad, catalog); !hasField(issues, "$.spec.install.endpoints."+slot+".address") {
			t.Fatal(issues)
		}
	}
}

func TestASelectedLoadBalancerAddressBelongsToOneCluster(t *testing.T) {
	cluster, catalog := fixture("libvirt", 3, false)
	lb := obj(api.LoadBalancer, "lb", m("bindAddresses", list(m("name", "vip", "address", "192.0.2.2"))))
	for _, slot := range endpointSlots {
		cluster = cluster.WithSpec(cluster.Spec().WithPath(m("source", m("type", "loadBalancer", "loadBalancerRef", "lb", "bindAddressRef", "vip")), "install", "endpoints", slot))
	}
	catalog = api.NewCatalog(append(catalog.Objects(), lb))
	cluster, _ = Normalize(cluster, catalog)
	if issues := append(validateEndpoints(cluster, catalog), addressclaims.Validate(cluster, catalog)...); len(issues) != 0 {
		t.Fatal(issues)
	}
	other := obj(api.OpenShiftCluster, "other", cluster.Spec())
	catalog = api.NewCatalog(append(catalog.Objects(), cluster, other))
	issues := addressclaims.Validate(other, catalog)
	if !hasIssue(issues, "$.spec.install.endpoints.api.source", cluster.Identity()) {
		t.Fatal(issues)
	}
}

func TestAuthoredBaremetalRefusesExternalEndpoints(t *testing.T) {
	cluster, catalog := fixture("libvirt", 3, false)
	cluster = cluster.WithSpec(cluster.Spec().WithPath(m("baremetal", m()), "install", "platform"))
	cluster, _ = Normalize(cluster, catalog)
	for _, slot := range endpointSlots {
		if issues := validateEndpoints(cluster, catalog); !hasField(issues, "$.spec.install.endpoints."+slot+".source.type") {
			t.Fatal(issues)
		}
	}
}

// A route's next hop is an address some device outside the cluster answers:
// it collides with a VIP the installer's holders must answer, but an external
// or load-balanced endpoint may be served by the nodes' own gateway device.
func TestARouteNextHopCollidesOnlyWithAnInstallerVIP(t *testing.T) {
	cluster, catalog := fixture("libvirt", 3, false)
	route := list(m("destination", "0.0.0.0/0", "next-hop-address", "192.0.2.2"))
	c := api.NewCatalog(append(catalog.Objects(), obj(api.NetworkConfig, "routed", m("nmstate", m("routes", m("config", route)))),
		obj(api.Machine, "inline-router", m("network", m("inline", m("nmstate", m("routes", m("config", route))))))))
	cluster = cluster.WithSpec(cluster.Spec().WithPath(m("address", "192.0.2.2"), "install", "endpoints", "api"))
	issues := addressclaims.Validate(cluster, c)
	if len(issues) != 2 || !strings.Contains(issues[0].Message, "Machine/inline-router at spec.network.inline.nmstate.routes.config[0].next-hop-address") ||
		!strings.Contains(issues[1].Message, "NetworkConfig/routed at spec.nmstate.routes.config[0].next-hop-address") {
		t.Fatalf("an installer VIP equal to a next hop: %+v", issues)
	}
	for _, source := range []api.Value{m("type", "external"), m("type", "loadBalancer", "loadBalancerRef", "edge")} {
		cluster = cluster.WithSpec(cluster.Spec().WithPath(source, "install", "endpoints", "api", "source"))
		if issues := addressclaims.Validate(cluster, c); len(issues) != 0 {
			t.Fatalf("a %s endpoint on the gateway device was refused: %+v", source.Get("type").Text(), issues)
		}
	}
}
