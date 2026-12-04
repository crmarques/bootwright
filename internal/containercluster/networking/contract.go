package networking

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, RetiresOffline: true, EntryPower: capability.EntryRunning}
}
