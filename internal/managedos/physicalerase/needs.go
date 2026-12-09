package physicalerase

import (
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (c Capability) NeedClasses() []reconciliation.NeedClass {
	return append(installation.MachineNeeds("the erase image's artifact endpoint"), installation.RetirementNeeds(c.retirementPolicies)...)
}
