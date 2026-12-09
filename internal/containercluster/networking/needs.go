package networking

import (
	"github.com/crmarques/bootwright/internal/addons"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (Capability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{Kind}, Target: "OpenShiftCluster", Provision: reconciliation.EveryBlock, Rule: "the cluster whose secondary networks it configures"},
		{Kinds: []string{Kind}, Target: "ClusterAddonBinding", Provision: addons.InstanceFamily, Rule: "the add-on instance on that cluster that provides `nmstate`"},
	}
}
