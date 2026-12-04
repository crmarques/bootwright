package account

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.PreparesHost, Faces: []capability.Face{capability.Abandon, capability.ControllerIndependence}, EntryPower: capability.EntryRunning,
		RecordsNoUnknownEvidence: "its observation reads the account ready, partial or absent, and a reading it cannot make is its failure (specs/api/machines.md#managed-lifecycle-enrollment)"}
}
