package v1alpha1

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	maxPools       = 16
	maxPoolEntries = 16
)

var poolFields = []string{"name", "addresses", "autoAssign", "networkRef", "interfaces", "serviceAllocation"}

// A pool shape is checked here, and each range joins the claims that
// validateAddressRanges compares across the whole blueprint.
func (g *bindingGraph) resolvePools(r *bindingRun, field string, rows []any) error {
	cluster, ok := r.target.Spec.(*OpenShiftClusterSpec)
	if !ok {
		return errors.New("addressPools require an OpenShiftCluster")
	}
	if len(rows) > maxPools {
		return fmt.Errorf("addressPools hold at most %d pools", maxPools)
	}
	blocked, err := g.nodeInterfaces(cluster)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	var claims []rangeClaim
	for i, row := range rows {
		item := nativeMap(row)
		if item == nil {
			return fmt.Errorf("pool %d must be a mapping", i)
		}
		for key := range item {
			if !slices.Contains(poolFields, key) {
				return fmt.Errorf("pool %d has the unknown field %q", i, key)
			}
		}
		name, _ := item["name"].(string)
		if !validName(name) || names[name] {
			return fmt.Errorf("pool %d requires a unique DNS label name", i)
		}
		names[name] = true
		addresses, ok := stringList(item["addresses"], 1, maxPoolEntries)
		if !ok {
			return fmt.Errorf("pool %s requires 1 to %d addresses", name, maxPoolEntries)
		}
		if v, present := item["autoAssign"]; present {
			if _, ok := v.(bool); !ok {
				return fmt.Errorf("pool %s autoAssign must be a boolean", name)
			}
		}
		ref, err := g.poolNetwork(cluster, name, item["networkRef"])
		if err != nil {
			return err
		}
		interfaces, err := poolInterfaces(name, item["interfaces"], blocked)
		if err != nil {
			return err
		}
		if err := checkAllocation(name, item["serviceAllocation"]); err != nil {
			return err
		}
		if len(interfaces) > 0 {
			if err := checkHostRouting(cluster, name, addresses); err != nil {
				return err
			}
		}
		values := make([]any, len(addresses))
		for j, a := range addresses {
			values[j] = a
		}
		claims = append(claims, rangeClaim{network: ref, pool: name, interfaced: len(interfaces) > 0, binding: r.name, field: fmt.Sprintf("%s[%d].addresses", field, i), target: r.target, values: values})
	}
	g.ranges = append(g.ranges, claims...)
	return nil
}

func stringList(v any, least, most int) ([]string, bool) {
	items, ok := v.([]any)
	if !ok || len(items) < least || len(items) > most {
		return nil, false
	}
	out := make([]string, len(items))
	for i, item := range items {
		s, ok := item.(string)
		if !ok || s == "" {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

func (g *bindingGraph) poolNetwork(cluster *OpenShiftClusterSpec, pool string, v any) (string, error) {
	if v == nil {
		return "", nil
	}
	ref, ok := v.(string)
	network, found := lookup[NetworkSpec](g.index, Network, ref)
	if !ok || !found {
		return "", fmt.Errorf("pool %s networkRef must name an existing Network", pool)
	}
	for _, node := range cluster.Nodes {
		m, ok := lookup[MachineSpec](g.index, Machine, node.MachineRef)
		if !ok || len(network.SiteRefs) > 0 && !slices.Contains(network.SiteRefs, m.SiteRef) {
			return "", fmt.Errorf("pool %s: Network/%s is unavailable on Machine/%s", pool, ref, node.MachineRef)
		}
	}
	return ref, nil
}

func poolInterfaces(pool string, v any, blocked map[string]string) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	interfaces, ok := stringList(v, 1, maxPoolEntries)
	if !ok {
		return nil, fmt.Errorf("pool %s interfaces must hold 1 to %d names", pool, maxPoolEntries)
	}
	seen := map[string]bool{}
	for _, name := range interfaces {
		if len(name) > 15 || strings.ContainsAny(name, "/ \t") || seen[name] {
			return nil, fmt.Errorf("pool %s interface %q is not a unique interface name", pool, name)
		}
		seen[name] = true
		if name == "br-ex" {
			return nil, fmt.Errorf("pool %s interface br-ex is built from the install interface", pool)
		}
		if machine := blocked[name]; machine != "" {
			return nil, fmt.Errorf("pool %s interface %s carries the default route or the install address of Machine/%s", pool, name, machine)
		}
	}
	return interfaces, nil
}

// The interfaces that carry a default route or the install address of a node.
func (g *bindingGraph) nodeInterfaces(cluster *OpenShiftClusterSpec) (map[string]string, error) {
	blocked := map[string]string{}
	for _, node := range cluster.Nodes {
		m, ok := lookup[MachineSpec](g.index, Machine, node.MachineRef)
		if !ok || m.Network == nil {
			continue
		}
		for _, a := range m.Network.Addresses {
			if m.Network.InstallAddressRef == a.Name || m.Network.InstallAddressRef == "" && len(m.Network.Addresses) == 1 {
				blocked[a.Interface] = node.MachineRef
			}
		}
		if config, ok := lookup[MachineNetworkConfigSpec](g.index, MachineNetworkConfig, m.Network.ConfigRef); ok {
			layout, err := config.layout()
			if err != nil {
				return nil, err
			}
			for name := range layout.defaults {
				blocked[name] = node.MachineRef
			}
		}
	}
	return blocked, nil
}

func checkHostRouting(cluster *OpenShiftClusterSpec, pool string, addresses []string) error {
	var gateway *OVNGatewayConfig
	if n := cluster.Networking; n != nil && n.OVNKubernetesConfig != nil {
		gateway = n.OVNKubernetesConfig.GatewayConfig
	}
	if gateway == nil || gateway.RoutingViaHost == nil || !*gateway.RoutingViaHost {
		return fmt.Errorf("pool %s announces on interfaces, which needs gatewayConfig.routingViaHost: true on the cluster", pool)
	}
	for _, a := range addresses {
		if r, ok := parseInterval(a); ok && r.first.Is6() && gateway.IPForwarding != "Global" {
			return fmt.Errorf("pool %s announces IPv6 addresses on interfaces, which needs gatewayConfig.ipForwarding: Global on the cluster", pool)
		}
	}
	return nil
}

func checkAllocation(pool string, v any) error {
	if v == nil {
		return nil
	}
	allocation := nativeMap(v)
	if allocation == nil {
		return fmt.Errorf("pool %s serviceAllocation must be a mapping", pool)
	}
	for key := range allocation {
		if !slices.Contains([]string{"namespaces", "namespaceSelectors", "serviceSelectors"}, key) {
			return fmt.Errorf("pool %s serviceAllocation has the unknown field %q", pool, key)
		}
	}
	total := 0
	for _, list := range slices.Sorted(maps.Keys(allocation)) {
		items, ok := allocation[list].([]any)
		if !ok || len(items) > maxPoolEntries {
			return fmt.Errorf("pool %s serviceAllocation.%s must be a list of at most %d entries", pool, list, maxPoolEntries)
		}
		total += len(items)
		for j, item := range items {
			if list == "namespaces" {
				if s, ok := item.(string); !ok || !validName(s) {
					return fmt.Errorf("pool %s serviceAllocation.namespaces[%d] must be a DNS label", pool, j)
				}
				continue
			}
			if err := checkSelector(item); err != nil {
				return fmt.Errorf("pool %s serviceAllocation.%s[%d]: %w", pool, list, j, err)
			}
		}
	}
	if total == 0 {
		return fmt.Errorf("pool %s serviceAllocation selects no Service", pool)
	}
	return nil
}

func checkSelector(v any) error {
	selector := nativeMap(v)
	labels := nativeMap(selector["matchLabels"])
	if len(selector) != 1 || len(labels) == 0 {
		return errors.New("a selector is a nonempty matchLabels map")
	}
	for key, value := range labels {
		s, ok := value.(string)
		if !ok || !validLabelKey(key) || len(s) > 63 || s != "" && !labelPart.MatchString(s) {
			return fmt.Errorf("invalid label %q", key)
		}
	}
	return nil
}

func validLabelKey(key string) bool {
	prefix, name, qualified := strings.Cut(key, "/")
	if !qualified {
		name = prefix
	} else if !validDomain(prefix) {
		return false
	}
	return len(name) <= 63 && labelPart.MatchString(name)
}
