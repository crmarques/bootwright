package libvirt

import (
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
	"github.com/crmarques/bootwright/internal/substrate/registeredpower"
)

func (MachineCapability) RegisteredMachine(proof lifecycle.BlockEvidence) (registeredpower.RegisteredMachine, machine.HardwareIdentity, bool, error) {
	frozen, err := DecodeMachineRequest(proof.Block.Request)
	if err != nil {
		return registeredpower.RegisteredMachine{}, machine.HardwareIdentity{}, false, err
	}
	if err := ValidateMachinePresence(proof.Evidence, frozen, proof.Block.RequestDigest); err != nil {
		return registeredpower.RegisteredMachine{}, machine.HardwareIdentity{}, false, err
	}
	return registeredpower.RegisteredMachine{
		Arm: substrate.ArmLibvirt, Placement: frozen.Placement,
		Context: frozen.Identity.Context, Object: frozen.Identity.Object, Block: frozen.Identity.Block,
		Controller: substrate.Controller{Endpoint: frozen.Controller.Endpoint, CredentialsRef: frozen.Controller.CredentialsRef,
			TrustBundleRef: frozen.Controller.CertificateRef, TLSVerify: true},
	}, machine.HardwareIdentity{UUID: frozen.UUID}, true, nil
}
