package hostfirewall

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.PreparesHost, Faces: []capability.Face{capability.Relax}, RetirementNeed: reconciliation.NeedRootGone, CarriesRemovalPreparation: true, EntryPower: capability.EntryRunning,
		Preparation: "its removal records what it took off the installed host before it powers the host off, which no later read can prove (specs/state-reconciliation.md#operation-records)"}
}
