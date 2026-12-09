package kubevirt

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate"
)

func (c HostCapability) NeedClasses() []reconciliation.NeedClass {
	return append([]reconciliation.NeedClass{
		{Kinds: []string{HostKind}, Target: clusterKind, Provision: reconciliation.EveryBlock, Fields: []string{"spec.kubevirt.hostClusterRef"}},
	}, c.needs...)
}

func (MachineCapability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{MachineKind}, Target: HostKind, Provision: substrate.HostFamily, Fields: []string{"spec.hardware.providerRef"}},
	}
}
