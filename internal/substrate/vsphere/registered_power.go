package vsphere

import (
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
	"github.com/crmarques/bootwright/internal/substrate/registeredpower"
)

func (MachineCapability) RegisteredMachine(proof lifecycle.BlockEvidence) (registeredpower.RegisteredMachine, machine.HardwareIdentity, bool, error) {
	frozen, err := DecodeRequest(proof.Block.Request)
	if err != nil {
		return registeredpower.RegisteredMachine{}, machine.HardwareIdentity{}, false, err
	}
	pin, found, err := PinnedIdentity(proof.Object, []lifecycle.BlockEvidence{proof})
	if err != nil || !found {
		return registeredpower.RegisteredMachine{}, machine.HardwareIdentity{}, false, err
	}
	return registeredpower.RegisteredMachine{
		Arm: substrate.ArmVSphere, Placement: frozen.Placement, Controller: frozen.Controller(),
		Context: frozen.Identity.Context, Object: frozen.Identity.Object, Block: frozen.Identity.Block,
	}, pin, true, nil
}
