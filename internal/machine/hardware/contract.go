package hardware

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.ClaimsMachine, EntryPower: capability.EntryRunning}
}
