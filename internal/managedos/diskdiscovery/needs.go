package diskdiscovery

import (
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (Capability) NeedClasses() []reconciliation.NeedClass {
	return append(installation.MachineNeeds("the discovery image's artifact endpoint"),
		reconciliation.NeedClass{Kinds: []string{installation.Kind}, Target: "OpenShiftCluster", Provision: "cluster-media", Rule: "the cluster whose discovery image the agent-installed node boots"})
}
