package registeredpower

import (
	"errors"

	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

// RegisteredMachine is the target and placement the owning apply froze.
type RegisteredMachine struct {
	Arm                    substrate.Arm
	Placement              machine.Placement
	Controller             substrate.Controller
	Context, Object, Block string
}

// RegisteredPower reopens the Machine proof for a registered power transition.
type RegisteredPower interface {
	RegisteredMachine(lifecycle.BlockEvidence) (RegisteredMachine, machine.HardwareIdentity, bool, error)
}

func CheckMachineArm(contract capability.Contract, bound any) error {
	_, registered := bound.(RegisteredPower)
	if registered != (contract.Role == capability.RealizesMachine) {
		return errors.New("offers registered Machine power exactly when its role realizes a Machine, and this one does not")
	}
	return nil
}
