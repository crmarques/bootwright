package kubevirt

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (MachineCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.RealizesMachine, Faces: []capability.Face{capability.StartPower, capability.RootReset, capability.Deletion, capability.Relax},
		ProbesQuiescence: true, RootReset: capability.Identity{Implementation: RootResetImplementation, ContentDigest: RootResetContentDigest()}, EntryPower: capability.EntryOff}
}

func (HostCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Service, EntryPower: capability.EntryRunning}
}
