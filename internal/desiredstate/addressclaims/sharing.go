package addressclaims

import (
	"net/netip"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/network"
	"github.com/crmarques/bootwright/internal/substrate"
)

type location struct {
	network string
	host    api.Object
	sites   []string
	refs    []string
}

func claimLocation(holder api.Object, catalog api.Catalog) location {
	spec := holder.Spec()
	switch holder.Kind() {
	case api.Network:
		provider, _ := catalog.Find(api.InfraProvider, substrate.ManagedNetworkProvider(holder))
		host, _ := catalog.Find(api.Machine, substrate.HostMachine(provider))
		return location{network: holder.Name(), host: host}
	case api.InfraProvider:
		host, _ := catalog.Find(api.Machine, substrate.HostMachine(holder))
		return location{host: host, sites: []string{host.Spec().Get("site").Text()}}
	case api.Machine:
		return location{host: holder, sites: []string{spec.Get("site").Text()}}
	case api.DNSServer, api.NTPServer, api.Proxy, api.ArtifactServer, api.Registry:
		host, _ := catalog.Find(api.Machine, spec.Get("machineRef").Text())
		return location{host: host, sites: []string{host.Spec().Get("site").Text()}}
	case api.ClusterAddonBinding:
		cluster, _ := catalog.Find(api.OpenShiftCluster, spec.Get("clusterRef").Text())
		return clusterLocation(cluster, catalog)
	case api.CephSMBResource:
		cluster, _ := catalog.Find(api.CephCluster, spec.Get("clusterRef").Text())
		return clusterLocation(cluster, catalog)
	case api.OpenShiftCluster, api.CephCluster:
		return clusterLocation(holder, catalog)
	}
	return location{}
}

func clusterLocation(cluster api.Object, catalog api.Catalog) location {
	out := location{refs: cluster.Spec().Get("networking", "machineNetworkRefs").Strings()}
	for _, name := range api.ClusterNodeMachines(cluster) {
		if machine, found := catalog.Find(api.Machine, name); found {
			out.sites = append(out.sites, machine.Spec().Get("site").Text())
		}
	}
	return out
}

func (l location) hostHolds(address netip.Addr, catalog api.Catalog) bool {
	if address.IsLoopback() {
		return true
	}
	for _, entry := range l.host.Spec().Get("network", "addresses").Items() {
		if declared, ok := parseAddress(entry.Get("address").Text()); ok && declared == address {
			return true
		}
	}
	for _, provider := range substrate.ProvidersOn(catalog, substrate.ArmLibvirt) {
		if substrate.HostMachine(provider) != l.host.Name() {
			continue
		}
		for _, held := range substrate.AddressClaims(provider) {
			if bind, ok := parseAddress(held.Address); ok && bind == address {
				return true
			}
		}
		for _, managed := range substrate.ManagedNetworksOf(catalog, provider) {
			if bind, ok := substrate.HostAddress(managed); ok && bind.Addr().Unmap() == address {
				return true
			}
		}
	}
	return false
}

// scope only proves isolation when there is one applicable network for the
// whole interval. The context remains the scope of an ambiguous address.
func (l location) scope(first, last netip.Addr, networks []network.Held) string {
	var candidates []api.Object
	for _, item := range networks {
		if !item.Prefix.Contains(first) || !item.Prefix.Contains(last) {
			continue
		}
		if l.network != "" && item.Network.Name() != l.network {
			continue
		}
		if slices.ContainsFunc(l.sites, func(site string) bool { return !network.Serves(item.Network, site) }) {
			continue
		}
		candidates = append(candidates, item.Network)
	}
	explicit := slices.Clone(candidates)
	explicit = slices.DeleteFunc(explicit, func(item api.Object) bool { return !slices.Contains(l.refs, item.Name()) })
	if len(explicit) != 0 {
		candidates = explicit
	}
	if len(candidates) != 1 || !substrate.IsManagedNetwork(candidates[0]) {
		return ""
	}
	switch candidates[0].Spec().Get("libvirt", "forward").Text() {
	case "", "none", "nat":
		return candidates[0].Name()
	}
	return ""
}

var sharingRules = []func(claim, claim) bool{
	// Claims of one object may alias, and separate managed networks isolate IPs.
	func(a, b claim) bool {
		return a.holder.Identity() == b.holder.Identity() || a.scope != "" && b.scope != "" && a.scope != b.scope
	},
	// A gateway is reusable and may own its router's host address. Only
	// installer-owned cluster endpoints compete with routers for a VIP.
	func(a, b claim) bool {
		return a.class == nextHop && (b.class == nextHop || b.class == hostAddress || b.class == serviceBind && b.onHostIP ||
			b.class == clusterEndpoint && b.source.Get("type").Text() != "" && b.source.Get("type").Text() != "installer")
	},
	endpointUses,
	samePhysicalHost,
	// Ceph validates its own service addresses. MetalLB checks pools of one
	// binding, which the same-holder rule above leaves to package admission.
	func(a, b claim) bool { return a.class == serviceVIP && b.class == serviceVIP },
}

func permitsSharing(a, b claim) bool {
	for _, rule := range sharingRules {
		if rule(a, b) || rule(b, a) {
			return true
		}
	}
	return false
}

func samePhysicalHost(a, b claim) bool {
	return a.physicalHost != "" && a.physicalHost == b.physicalHost &&
		(a.onHostIP && b.onHostIP || a.providedBind && b.providedBind)
}

func endpointUses(endpoint, owner claim) bool {
	if endpoint.class != clusterEndpoint {
		return false
	}
	switch endpoint.source.Get("type").Text() {
	case "node":
		nodes := api.ClusterNodeMachines(endpoint.holder)
		return owner.holder.Kind() == api.Machine && owner.class == hostAddress &&
			len(nodes) == 1 && nodes[0] == owner.holder.Name()
	case "loadBalancer":
		if owner.class != loadBalancerBind || endpoint.source.Get("loadBalancerRef").Text() != owner.holder.Name() {
			return false
		}
		bind := endpoint.source.Get("bindAddressRef").Text()
		return bind == owner.source.Text() || bind == "" && owner.holder.Spec().Get("bindAddresses").Len() == 1
	}
	return false
}
