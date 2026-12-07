package openshift

import (
	"net/netip"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/substrate"
)

type VirtualIP struct{ Slot, Address, Bridge string }

func VirtualIPs(catalog api.Catalog, cluster api.Object, controller string) []VirtualIP {
	if cluster.Spec().Get("nodes").Len() < 2 || Platform(cluster.Spec()) != "baremetal" {
		return []VirtualIP{}
	}
	result := InstallerVIPs(cluster)
	for i := range result {
		address, _ := netip.ParseAddr(result[i].Address)
		if address.Is4() && controller != "" {
			for _, provider := range catalog.OfKind(api.InfraProvider) {
				if substrate.HostMachine(provider) != controller {
					continue
				}
				for _, managed := range substrate.ManagedNetworksOf(catalog, provider) {
					network, _ := substrate.ManagedSegmentNetwork(substrate.NetworkSegment(managed))
					if prefix, err := netip.ParsePrefix(network.Prefix); err == nil && prefix.Contains(address) {
						result[i].Bridge = network.HostDevice()
					}
				}
			}
		}
	}
	return result
}

// InstallerVIPs returns the effective addresses owned by the installer.
// The frozen request's libvirt bridge projection remains in VirtualIPs.
func InstallerVIPs(cluster api.Object) []VirtualIP {
	result := []VirtualIP{}
	if !installerHoldsVIPs(cluster) {
		return result
	}
	for _, slot := range endpointSlots {
		endpoint := cluster.Spec().Get("install", "endpoints", slot)
		if sourceType(endpoint) != "installer" {
			continue
		}
		ip := VirtualIP{Slot: slot, Address: endpoint.Get("address").Text()}
		if _, err := netip.ParseAddr(ip.Address); err != nil {
			continue
		}
		result = append(result, ip)
	}
	return result
}
