package v1alpha1

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
)

// Only the effective run gets projected values. Preserve authored declarations
// and other targets sharing the same list.
func (g *bindingGraph) resolveAttachments(r *bindingRun, field string, rows []any) ([]any, error) {
	cluster, ok := r.target.Spec.(*OpenShiftClusterSpec)
	if !ok {
		return nil, errors.New("networkAttachments require an OpenShiftCluster")
	}
	names := map[string]bool{}
	links := map[string]bool{}
	bridges := map[string]bool{}
	var out []any
	for i, row := range rows {
		item := maps.Clone(nativeMap(row))
		name, _ := item["name"].(string)
		ref, _ := item["networkRef"].(string)
		network, found := lookup[NetworkSpec](g.index, Network, ref)
		if !found || name == "" || names[name] {
			return nil, fmt.Errorf("item %d requires a unique name and an existing networkRef", i)
		}
		names[name] = true
		for _, node := range cluster.Nodes {
			m, ok := lookup[MachineSpec](g.index, Machine, node.MachineRef)
			if !ok || len(network.SiteRefs) > 0 && !slices.Contains(network.SiteRefs, m.SiteRef) {
				return nil, fmt.Errorf("Network/%s is unavailable on Machine/%s", ref, node.MachineRef)
			}
		}
		if _, ok := item["vlan"]; ok {
			return nil, errors.New("VLAN derives from networkRef")
		}
		switch item["tagging"] {
		case "Host", "Access":
			if network.VLAN == nil {
				return nil, fmt.Errorf("Network/%s requires a VLAN", ref)
			}
			item["vlan"] = *network.VLAN
		case "Untagged":
		default:
			return nil, fmt.Errorf("item %d requires Host, Access or Untagged tagging", i)
		}
		if v, exists := item["mtu"]; exists {
			mtu, ok := v.(int)
			if !ok || mtu < 576 || mtu > 65535 || network.MTU != nil && mtu > *network.MTU || network.IPv6 != nil && mtu < 1280 {
				return nil, fmt.Errorf("item %d has incompatible MTU", i)
			}
		}
		if bridge, present := item["bridge"].(string); present {
			if bridges[bridge] {
				return nil, errors.New("duplicate bridge ownership")
			}
			bridges[bridge] = true
			port, _ := item["interface"].(string)
			if item["tagging"] == "Host" && (port == "" || len(fmt.Sprint(port, ".", item["vlan"])) > 15) {
				return nil, errors.New("invalid host VLAN interface")
			}
			for _, node := range cluster.Nodes {
				m, _ := lookup[MachineSpec](g.index, Machine, node.MachineRef)
				if err := g.checkBridgePort(m, port, item); err != nil {
					return nil, fmt.Errorf("Machine/%s: %w", node.MachineRef, err)
				}
			}
			link := fmt.Sprint(port, "/", item["vlan"])
			if port != "" && links[link] {
				return nil, errors.New("duplicate bridge uplink")
			}
			links[link] = true
		}
		ipam := nativeMap(item["ipam"])
		if ipam["mode"] == "Enabled" {
			values, _ := ipam["subnets"].([]any)
			if len(values) == 0 {
				return nil, errors.New("enabled IPAM needs dedicated subnets")
			}
			for _, val := range values {
				cidr, _ := val.(string)
				prefix, err := netip.ParsePrefix(cidr)
				if err != nil || prefix != prefix.Masked() {
					return nil, errors.New("invalid IPAM subnet")
				}
				for _, sub := range []*Subnet{network.IPv4, network.IPv6} {
					if sub != nil && sub.Gateway != "" {
						gw, _ := netip.ParseAddr(sub.Gateway)
						if prefix.Contains(gw) {
							return nil, errors.New("IPAM includes the gateway")
						}
					}
				}
			}
			g.ranges = append(g.ranges, rangeClaim{network: ref, binding: r.name, field: field, target: r.target, values: values})
		}
		out = append(out, item)
	}
	return out, nil
}

// An addition must not move an installer-owned port, address or VLAN.
func (g *bindingGraph) checkBridgePort(m *MachineSpec, port string, item map[string]any) error {
	if port == "" || m.Network == nil {
		return nil
	}
	link := port
	if item["vlan"] != nil {
		link = fmt.Sprint(port, ".", item["vlan"])
	}
	for _, addr := range m.Network.Addresses {
		if addr.Interface == link || addr.Interface == item["bridge"] {
			return errors.New("bridge would capture an addressed interface")
		}
	}
	cfg, ok := lookup[MachineNetworkConfigSpec](g.index, MachineNetworkConfig, m.Network.ConfigRef)
	if !ok {
		return nil
	}
	interfaces, _ := cfg.NMState["interfaces"].([]any)
	for _, raw := range interfaces {
		iface := nativeMap(raw)
		vlan := nativeMap(iface["vlan"])
		if iface["name"] == item["bridge"] || vlan["base-iface"] == port && (item["vlan"] == nil || fmt.Sprint(vlan["id"]) == fmt.Sprint(item["vlan"])) {
			return errors.New("bridge conflicts with an installation interface")
		}
		if iface["name"] == port {
			if iface["controller"] != nil {
				return errors.New("uplink is already a member port")
			}
			mtu, _ := iface["mtu"].(int)
			requested, _ := item["mtu"].(int)
			if mtu > 0 && requested > mtu {
				return errors.New("uplink MTU exceeded")
			}
		}
	}
	return nil
}
