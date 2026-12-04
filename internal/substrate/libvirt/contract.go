package libvirt

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

func (MachineCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.RealizesMachine, Faces: []capability.Face{capability.StartPower, capability.RootReset, capability.Deletion},
		ProbesQuiescence: true, RootReset: capability.Identity{Implementation: RootResetImplementation, ContentDigest: RootResetContentDigest()}, EntryPower: capability.EntryOff}
}

func (HostCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.InputCarrier, Faces: []capability.Face{capability.Carries}, Carried: []string{string(api.Network)}, EntryPower: capability.EntryRunning}
}
