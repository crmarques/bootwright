package managedservice

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (Service[R, E]) Contract() capability.Contract {
	return capability.Contract{Role: capability.RunsOnHost, EntryPower: capability.EntryRunning, ServesDependants: true}
}
