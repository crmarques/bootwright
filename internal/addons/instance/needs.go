package instance

import "github.com/crmarques/bootwright/internal/reconciliation"

func (Capability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{Kind}, Target: "OpenShiftCluster", Provision: reconciliation.EveryBlock, Fields: []string{"spec.clusterRef"}},
		{Kinds: []string{Kind}, Target: Kind, Provision: Family, Rule: "each instance on the same cluster providing a capability the package requires"},
		{Kinds: []string{Kind}, Target: "CephConsumer", Provision: "storage-consumer", Fields: []string{"spec.packages.fdf.cephConsumerRef"}},
	}
}
