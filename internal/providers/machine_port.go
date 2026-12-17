package providers

import (
	"context"

	"github.com/crmarques/bootwright/internal/engine"
)

// portPurpose selects the credential a machine-port consumer may read.
type portPurpose int

const (
	powerPurpose portPurpose = iota + 1
	// installPurpose covers a whole cluster installation, so a minted
	// host-cluster credential lives for the 4h install budget.
	installPurpose
)

// portPin is the public identity of the controller behind one machine.
type portPin struct {
	Arm, ControllerKind     string
	Endpoint, Login, Bundle string
	UUID, Serial            string
	MediaVolume             string
	Verification            string
	HostCluster             string
	LoginOnly               bool
	TPM                     any
}

// portSecret is what the controller login lends: a user and password, or
// only the user part, a kubeconfig or a connection URI, when the pin says LoginOnly.
type portSecret struct {
	User, Password, CA []byte
	Close              func()
}

// A machinePort pins the controller of one machine and lends its login.
// The pin reads only the driver and the record. Every caller checks its own
// preconditions before it asks for credentials.
type machinePort interface {
	pin(r engine.Record) (portPin, error)
	credentials(ctx context.Context, purpose portPurpose, write bool) (portSecret, error)
}

// portArm names the substrate arm behind a driver, or "" when the driver is
// no machine port or its record does not prove the machine.
func portArm(d engine.Driver, r engine.Record) string {
	port, ok := d.(machinePort)
	if !ok {
		return ""
	}
	pin, err := port.pin(r)
	if err != nil {
		return ""
	}
	return pin.Arm
}
