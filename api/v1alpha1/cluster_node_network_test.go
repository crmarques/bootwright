package v1alpha1

import "testing"

func nodeNetworkConfig(t *testing.T) (*MachineNetworkConfigSpec, []Object, *OpenShiftClusterSpec) {
	t.Helper()
	objects, _ := exampleDocuments(t)
	index := objectIndex(objects)
	config, ok := lookup[MachineNetworkConfigSpec](index, MachineNetworkConfig, "machine-east-virtual")
	cluster, found := lookup[OpenShiftClusterSpec](index, OpenShiftCluster, "hub-east")
	if !ok || !found {
		t.Fatal("the example has no hub-east network")
	}
	return config, objects, cluster
}

func routeOn(iface string) map[string]any {
	return map[string]any{"destination": "0.0.0.0/0", "next-hop-address": "192.0.2.65", "next-hop-interface": iface, "table-id": 254}
}

func TestClusterNodeNetworkRefusals(t *testing.T) {
	// Proves: OPENSHIFT-63
	for _, tc := range []struct {
		name   string
		change func(*MachineNetworkConfigSpec)
		want   string
	}{
		{"unchanged", func(*MachineNetworkConfigSpec) {}, ""},
		{"reserved br-int", func(c *MachineNetworkConfigSpec) {
			c.NMState["interfaces"] = append(c.NMState["interfaces"].([]any), map[string]any{"name": "br-int", "type": "dummy"})
		}, "openshift.node-network-unsupported"},
		{"open vswitch bridge", func(c *MachineNetworkConfigSpec) {
			c.NMState["interfaces"] = append(c.NMState["interfaces"].([]any), map[string]any{"name": "ovsbr0", "type": "ovs-bridge"})
		}, "openshift.node-network-unsupported"},
		{"bridge over the install interface", func(c *MachineNetworkConfigSpec) {
			c.NMState["interfaces"] = append(c.NMState["interfaces"].([]any), map[string]any{"name": "br0", "type": "linux-bridge", "bridge": map[string]any{"port": []any{map[string]any{"name": "eth0"}}}})
		}, "openshift.node-network-unsupported"},
		{"bridge over another interface", func(c *MachineNetworkConfigSpec) {
			c.NMState["interfaces"] = append(c.NMState["interfaces"].([]any), map[string]any{"name": "br1", "type": "linux-bridge", "bridge": map[string]any{"port": []any{map[string]any{"name": "eth1"}}}})
		}, ""},
		{"default route on another interface", func(c *MachineNetworkConfigSpec) {
			c.NMState["routes"] = map[string]any{"config": []any{routeOn("eth1")}}
		}, "openshift.node-network-unsupported"},
		{"two default routes", func(c *MachineNetworkConfigSpec) {
			c.NMState["routes"] = map[string]any{"config": []any{routeOn("eth0"), routeOn("eth1")}}
		}, "openshift.node-network-unsupported"},
		{"a removed default route does not count", func(c *MachineNetworkConfigSpec) {
			gone := routeOn("eth1")
			gone["state"] = "absent"
			c.NMState["routes"] = map[string]any{"config": []any{routeOn("eth0"), gone}}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, objects, _ := nodeNetworkConfig(t)
			tc.change(config)
			err := ValidateInfrastructure(objects)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if codes := problemCodes(err); len(codes) == 0 || codes[0] != tc.want {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestOVNMTULeavesRoomForEncapsulation(t *testing.T) {
	// Proves: OPENSHIFT-63
	for _, tc := range []struct {
		mtu  int
		want string
	}{{1400, ""}, {1401, "openshift.ovn-mtu-exceeded"}, {1500, "openshift.ovn-mtu-exceeded"}} {
		_, objects, cluster := nodeNetworkConfig(t)
		cluster.Networking.OVNKubernetesConfig = &OVNKubernetesConfig{MTU: &tc.mtu}
		err := ValidateInfrastructure(objects)
		if tc.want == "" {
			if err != nil {
				t.Fatalf("mtu %d: %v", tc.mtu, err)
			}
			continue
		}
		if codes := problemCodes(err); len(codes) == 0 || codes[0] != tc.want {
			t.Fatalf("mtu %d: %v", tc.mtu, err)
		}
	}
}
