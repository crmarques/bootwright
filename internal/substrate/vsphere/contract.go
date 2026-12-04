package vsphere

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (MachineCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.RealizesMachine, Faces: []capability.Face{capability.StartPower, capability.Deletion},
		NoRootReset: "a vSphere root disk reset is not built; a vSphere Machine is deleted, never reset (specs/substrates.md#vsphere-machine-realization)", ProbesQuiescence: true, EntryPower: capability.EntryOff}
}
