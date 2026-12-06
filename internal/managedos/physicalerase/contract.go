package physicalerase

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.PreparesHost, Faces: []capability.Face{capability.Relax, capability.RecordProves}, DecidedAtRun: true, EntryPower: capability.EntryOff,
		Preparation: "its removal records the verified erase receipt before the worker shuts down, and an erased disk cannot prove which attempt erased it (specs/state-reconciliation.md#operation-records)"}
}
