package addressclaims

import (
	"net/netip"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
)

// MetalLB admission already compares pools with their own cluster's endpoints
// and effective node network. Defer only claims present in those facts.
func checkedByPoolAdmission(poolClaim, peer claim, catalog api.Catalog) bool {
	if poolClaim.class != pool {
		return false
	}
	clusterName := poolClaim.holder.Spec().Get("clusterRef").Text()
	if peer.class == clusterEndpoint {
		return peer.holder.Name() == clusterName
	}
	if peer.class != hostAddress && peer.class != nextHop {
		return false
	}
	cluster, found := catalog.FindInCategory(api.ContainerClusterCategory, clusterName)
	if !found {
		return false
	}
	for _, name := range api.ClusterNodeMachines(cluster) {
		node, found := catalog.Find(api.Machine, name)
		if !found {
			continue
		}
		var sameNode bool
		switch peer.holder.Kind() {
		case api.Machine:
			sameNode = node.Name() == peer.holder.Name()
		case api.NetworkConfig:
			sameNode = node.Spec().Get("network", "configRef").Text() == peer.holder.Name()
		}
		if !sameNode {
			continue
		}
		native, issues := machine.ComposeNetwork(node, catalog)
		if len(issues) != 0 {
			continue
		}
		if peer.class == nextHop && composedNextHop(native, peer.first) ||
			peer.class == hostAddress && composedAssignment(node, native, catalog, peer.first) {
			return true
		}
	}
	return false
}

func composedNextHop(native api.Value, address netip.Addr) bool {
	return slices.ContainsFunc(native.Get("routes", "config").Items(), func(route api.Value) bool {
		next, err := netip.ParseAddr(route.Get("next-hop-address").Text())
		return err == nil && route.Get("state").Text() != "absent" && next.Unmap() == address
	})
}

func composedAssignment(node api.Object, native api.Value, catalog api.Catalog, address netip.Addr) bool {
	for _, entry := range node.Spec().Get("network", "addresses").Items() {
		iface, found := native.Get("interfaces").Named("name", entry.Get("interface").Text())
		if !found || iface.Get("state").Text() == "absent" || iface.Get("state").Text() == "ignore" {
			continue
		}
		if prefix, ok := machine.AssignedPrefix(node, catalog, entry); ok && prefix.Addr() == address {
			return true
		}
	}
	return false
}
