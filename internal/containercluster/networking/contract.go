package networking

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, RetiresOffline: "its network objects leave with the cluster (specs/openshift-clusters.md#post-installation-network-configuration)", EntryPower: capability.EntryRunning,
		KeptHosts: capability.Identity{Implementation: OnlineRemovalImplementation, ContentDigest: OnlineRemovalContentDigest()}}
}
