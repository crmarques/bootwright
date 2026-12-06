package baremetal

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
	if err := ValidatePresence(proof.Evidence, frozen, proof.Block.RequestDigest); err != nil {
		return registeredpower.RegisteredMachine{}, machine.HardwareIdentity{}, false, err
	}
	pin, err := ProvedIdentity(proof.Evidence)
	if err != nil {
		return registeredpower.RegisteredMachine{}, machine.HardwareIdentity{}, false, err
	}
	return registeredpower.RegisteredMachine{
		Arm: substrate.ArmBaremetal, Placement: frozen.Placement,
		Context: frozen.Identity.Context, Object: frozen.Identity.Object, Block: frozen.Identity.Block,
		Controller: substrate.Controller{Endpoint: frozen.Controller.Endpoint, CredentialsRef: frozen.Controller.CredentialsRef,
			TrustBundleRef: frozen.Controller.TrustBundleRef, TLSVerify: frozen.Controller.TLSVerify, TLSVerification: frozen.Controller.TLSVerification},
	}, pin, true, nil
}
