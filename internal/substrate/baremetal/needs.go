package baremetal

import "github.com/crmarques/bootwright/internal/reconciliation"

func (MachineCapability) NeedClasses() []reconciliation.NeedClass { return nil }
