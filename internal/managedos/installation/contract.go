package installation

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.PreparesHost, CarriesRemovalPreparation: true, EntryPower: capability.EntryOff,
		Preparation: "its apply records the proved marker before it withdraws or powers anything off, and its removal records its receipt before it powers the host off, which no later read can prove (specs/state-reconciliation.md#operation-records)"}
}

func (TreeCapability) Contract() capability.Contract {
	return capability.Contract{Role: capability.RunsOnHost, EntryPower: capability.EntryRunning}
}
