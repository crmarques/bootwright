package kubevirt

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
	if (frozen.HostCluster == "") == (frozen.KubeconfigRef == "") {
		return registeredpower.RegisteredMachine{}, machine.HardwareIdentity{}, false, nil
	}
	if err := ValidateMachinePresence(proof.Evidence, frozen, proof.Block.RequestDigest); err != nil {
		return registeredpower.RegisteredMachine{}, machine.HardwareIdentity{}, false, err
	}
	pin, found, err := PinnedIdentity(proof.Object, []lifecycle.BlockEvidence{proof})
	if err != nil || !found {
		return registeredpower.RegisteredMachine{}, machine.HardwareIdentity{}, false, err
	}
	return registeredpower.RegisteredMachine{
		Arm: substrate.ArmKubeVirt, Placement: frozen.Placement,
		Context: frozen.Identity.Context, Object: frozen.Identity.Object, Block: frozen.Identity.Block,
		Controller: substrate.Controller{Endpoint: substrate.KubeVirtEndpoint(frozen.Namespace, frozen.Name), CredentialsRef: frozen.KubeconfigRef,
			HostCluster: frozen.HostCluster, MediaVolume: frozen.MediaVolume, TLSVerify: true},
	}, pin, true, nil
}
