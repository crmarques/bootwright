package instance

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, RetiresOffline: "its objects leave with the cluster it belongs to (specs/add-ons.md#retirement)", EntryPower: capability.EntryRunning,
		KeptHosts: capability.Identity{Implementation: OnlineRemovalImplementation, ContentDigest: OnlineRemovalContentDigest()}}
}
