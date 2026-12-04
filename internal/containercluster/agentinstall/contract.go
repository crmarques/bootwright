package agentinstall

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (MediaCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, EntryPower: capability.EntryOff}
}

func (InstallCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Cluster, Faces: []capability.Face{capability.ProducedIdentity}, EntryPower: capability.EntryOff}
}
