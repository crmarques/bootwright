package libvirt

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

func (MachineCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.RealizesMachine, Faces: []capability.Face{capability.StartPower, capability.RootReset, capability.Deletion, capability.Relax},
		ProbesQuiescence: true, RootReset: capability.Identity{Implementation: RootResetImplementation, ContentDigest: RootResetContentDigest()}, EntryPower: capability.EntryOff}
}

func (HostCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.InputCarrier, Faces: []capability.Face{capability.Carries, capability.Relax}, Carried: []string{string(api.Network)}, EntryPower: capability.EntryRunning,
		Convergible: []capability.Convergible{
			{Fields: []string{"networks"}, Reason: "the network holds the provider's ownership marker and no domain uses it when it must restart (specs/substrates.md#provider-host-realization)"},
			{Fields: []string{"poolName", "poolPath"}, Reason: "the pool is absent or its owned autostart setting drifted (specs/substrates.md#provider-host-realization)"},
		}}
}
