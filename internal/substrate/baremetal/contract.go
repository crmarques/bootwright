package baremetal

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (MachineCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.RealizesMachine, Faces: []capability.Face{capability.StartPower, capability.Release},
		NoRootReset: "a bare-metal server is released to its owner, never reset or deleted (specs/substrates.md#physical-machine-realization)", EntryPower: capability.EntryOff}
}
