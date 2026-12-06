package diskdiscovery

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.PreparesHost, RetirementNeed: reconciliation.NeedRootGone, DecidedAtRun: true, EntryPower: capability.EntryRunning,
		Preparation: "its inventory is bound to the attempt that read it by a nonce no later read can reproduce (specs/state-reconciliation.md#operation-records)"}
}
