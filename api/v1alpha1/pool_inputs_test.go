package v1alpha1

import (
	"fmt"
	"strings"
	"testing"
)

func pool(name string, addresses ...any) map[string]any {
	return map[string]any{"name": name, "addresses": addresses}
}

func with(p map[string]any, key string, value any) map[string]any {
	p[key] = value
	return p
}

func routingViaHost(m map[string]Object, global bool) {
	gateway := &OVNGatewayConfig{RoutingViaHost: new(true)}
	if global {
		gateway.IPForwarding = "Global"
	}
	c := m["OpenShiftCluster/ocp-east"].Spec.(*OpenShiftClusterSpec)
	c.Networking.OVNKubernetesConfig = &OVNKubernetesConfig{GatewayConfig: gateway}
}

// Proves: PACKAGES-53, PACKAGES-7.
func TestAddressPools(t *testing.T) {
	east := "192.0.2."
	cephPublic := "198.51.100."
	for _, tc := range []struct {
		name, refusal string
		prepare       func(map[string]Object)
		pools         []any
	}{
		{name: "two pools in the machine network", pools: []any{
			pool("services", east+"100-"+east+"109"),
			with(pool("ingress", east+"110-"+east+"119"), "serviceAllocation", map[string]any{
				"namespaces": []any{"apps"},
				"serviceSelectors": []any{map[string]any{"matchLabels": map[string]any{
					"ingresscontroller.operator.openshift.io/owning-ingresscontroller": "secondary"}}},
			}),
		}},
		{name: "pool limited to interfaces of the machine network", prepare: func(m map[string]Object) { routingViaHost(m, false) }, pools: []any{
			with(pool("services", east+"100-"+east+"109"), "interfaces", []any{"bond0.102"}),
		}},
		{name: "pool on a secondary network", prepare: func(m map[string]Object) { routingViaHost(m, false) }, pools: []any{
			pool("services", east+"100-"+east+"109"),
			with(with(pool("storage", cephPublic+"200-"+cephPublic+"209"), "networkRef", "ceph-public"), "interfaces", []any{"br-ceph-public"}),
		}},
		{name: "secondary network without interfaces", refusal: "pool storage addresses[0]: Network/ceph-public is no machine network of the cluster, so the pool must list interfaces", pools: []any{
			with(pool("storage", cephPublic+"200-"+cephPublic+"209"), "networkRef", "ceph-public"),
		}},
		{name: "secondary network with a node without an address", refusal: "declares no address in Network/machine-west", prepare: func(m map[string]Object) {
			routingViaHost(m, false)
			m["Network/machine-west"].Spec.(*NetworkSpec).SiteRefs = nil
		}, pools: []any{
			with(with(pool("west", "192.0.2.200-192.0.2.209"), "networkRef", "machine-west"), "interfaces", []any{"br-west"}),
		}},
		{name: "range outside the Network", refusal: "range is outside Network/ceph-public", prepare: func(m map[string]Object) { routingViaHost(m, false) }, pools: []any{
			with(with(pool("storage", east+"100-"+east+"109"), "networkRef", "ceph-public"), "interfaces", []any{"br-ceph-public"}),
		}},
		{name: "range outside the machine network", refusal: "outside the target's reachable machine networks", pools: []any{
			pool("services", cephPublic+"200-"+cephPublic+"209"),
		}},
		{name: "range holds a node address", refusal: "range contains a reserved address", pools: []any{
			pool("services", east+"80-"+east+"90"),
		}},
		{name: "pools overlap", refusal: "range overlaps another effective range", pools: []any{
			pool("services", east+"100-"+east+"109"), pool("other", east+"105-"+east+"115"),
		}},
		{name: "network unavailable at a node site", refusal: "Network/machine-west is unavailable on Machine/ocp-east-01", pools: []any{
			with(with(pool("west", "192.0.2.200-192.0.2.209"), "networkRef", "machine-west"), "interfaces", []any{"bond0.102"}),
		}},
		{name: "unknown Network", refusal: "networkRef must name an existing Network", pools: []any{
			with(pool("services", east+"100-"+east+"109"), "networkRef", "missing"),
		}},
		{name: "interface br-ex", refusal: "interface br-ex is built from the install interface", prepare: func(m map[string]Object) { routingViaHost(m, false) }, pools: []any{
			with(pool("services", east+"100-"+east+"109"), "interfaces", []any{"br-ex"}),
		}},
		{name: "default route interface", refusal: "carries the default route or the install address", prepare: func(m map[string]Object) { routingViaHost(m, false) }, pools: []any{
			with(pool("services", east+"100-"+east+"109"), "interfaces", []any{"bond0.101"}),
		}},
		{name: "interfaces without host routing", refusal: "needs gatewayConfig.routingViaHost: true", pools: []any{
			with(pool("services", east+"100-"+east+"109"), "interfaces", []any{"bond0.102"}),
		}},
		{name: "IPv6 pool on interfaces without global forwarding", refusal: "needs gatewayConfig.ipForwarding: Global", prepare: func(m map[string]Object) { routingViaHost(m, false) }, pools: []any{
			with(pool("services", "2001:db8::10-2001:db8::19"), "interfaces", []any{"bond0.102"}),
		}},
		{name: "duplicate interface", refusal: "is not a unique interface name", prepare: func(m map[string]Object) { routingViaHost(m, false) }, pools: []any{
			with(pool("services", east+"100-"+east+"109"), "interfaces", []any{"bond0.102", "bond0.102"}),
		}},
		{name: "duplicate name", refusal: "requires a unique DNS label name", pools: []any{
			pool("services", east+"100-"+east+"109"), pool("services", east+"110-"+east+"119"),
		}},
		{name: "unknown field", refusal: `unknown field "l2"`, pools: []any{
			with(pool("services", east+"100-"+east+"109"), "l2", map[string]any{}),
		}},
		{name: "empty allocation", refusal: "serviceAllocation selects no Service", pools: []any{
			with(pool("services", east+"100-"+east+"109"), "serviceAllocation", map[string]any{"namespaces": []any{}}),
		}},
		{name: "selector without labels", refusal: "a selector is a nonempty matchLabels map", pools: []any{
			with(pool("services", east+"100-"+east+"109"), "serviceAllocation", map[string]any{"serviceSelectors": []any{map[string]any{"matchLabels": map[string]any{}}}}),
		}},
		{name: "namespace that is no DNS label", refusal: "must be a DNS label", pools: []any{
			with(pool("services", east+"100-"+east+"109"), "serviceAllocation", map[string]any{"namespaces": []any{"Apps"}}),
		}},
		{name: "too many addresses", refusal: "requires 1 to 16 addresses", pools: []any{
			pool("services", east+"100", east+"101", east+"102", east+"103", east+"104", east+"105", east+"106", east+"107", east+"108", east+"109", east+"110", east+"111", east+"112", east+"113", east+"114", east+"115", east+"116"),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects, docs := exampleDocuments(t)
			index := objectIndex(objects)
			if tc.prepare != nil {
				tc.prepare(index)
			}
			b := index["AddonBinding/load-balancer"].Spec.(*AddonBindingSpec)
			b.Overrides[0].Inputs.Values["pools"] = tc.pools
			err := ValidateBlueprint(objects, docs)
			if tc.refusal == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.refusal) {
				t.Fatalf("expected %q, got %v", tc.refusal, err)
			}
		})
	}
}

// Proves: PACKAGES-53.
func TestAddressPoolsLimit(t *testing.T) {
	objects, docs := exampleDocuments(t)
	b := objectIndex(objects)["AddonBinding/load-balancer"].Spec.(*AddonBindingSpec)
	var pools []any
	for i := range 17 {
		pools = append(pools, pool(fmt.Sprintf("p%d", i), fmt.Sprintf("192.0.2.%d", 100+i)))
	}
	b.Overrides[0].Inputs.Values["pools"] = pools
	if err := ValidateBlueprint(objects, docs); err == nil || !strings.Contains(err.Error(), "at most 16 pools") {
		t.Fatalf("expected the pool limit, got %v", err)
	}
}

// A binding that a previous build recorded against metallb 0.1.1 keeps
// validating with that pinned package: the flat pool inputs stay valid.
// Proves: PACKAGES-7.
func TestPinnedFlatPoolPackageStillValidates(t *testing.T) {
	objects, docs := exampleDocuments(t)
	old, err := Decode(readFixture(t, "testdata/metallb-0.1.1.yaml"))
	if err != nil || len(old) != 1 {
		t.Fatal(err)
	}
	for i, d := range docs {
		if d.Identity() == "Addon/metallb" {
			docs[i] = old[0]
		}
	}
	b := objectIndex(objects)["AddonBinding/load-balancer"].Spec.(*AddonBindingSpec)
	b.Addon.Version = "0.1.1"
	b.Inputs.Values["poolName"] = "services"
	b.Inputs.Values["autoAssign"] = false
	for i, addresses := range []string{"192.0.2.100-192.0.2.109", "192.0.2.230-192.0.2.239"} {
		b.Overrides[i].Inputs.Values = map[string]any{"addresses": []any{addresses}}
	}
	if err := ValidateBlueprint(objects, docs); err != nil {
		t.Fatal(err)
	}
	b.Overrides[1].Inputs.Values["addresses"] = []any{"192.0.2.100-192.0.2.109"}
	if err := ValidateBlueprint(objects, docs); err == nil {
		t.Fatal("accepted an overlapping flat range")
	}
}
