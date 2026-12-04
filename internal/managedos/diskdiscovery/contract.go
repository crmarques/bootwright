package diskdiscovery

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

func (Capability) Contract() capability.Contract {
	return capability.Contract{Role: capability.PreparesHost, RetirementNeed: reconciliation.NeedRootGone, DecidedAtRun: true, EntryPower: capability.EntryRunning}
}
