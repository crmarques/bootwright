package physicalerase

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.PreparesHost, Faces: []capability.Face{capability.Relax}, DecidedAtRun: true, EntryPower: capability.EntryOff}
}
