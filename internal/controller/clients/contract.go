package clients

import "github.com/crmarques/bootwright/internal/reconciliation/capability"

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.Service, EntryPower: capability.EntryRunning,
		RecordsNoUnknownEvidence: "its resolution reads presence again and proves the selected closure complete or absent, and a reading it cannot make is its failure (specs/controller.md#the-controller-stage)"}
}
