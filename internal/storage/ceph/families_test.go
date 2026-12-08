package ceph

import (
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func familyPlan(verb reconciliation.Verb, definitions []reconciliation.BlockDefinition) (reconciliation.Plan, error) {
	families := map[string]string{Implementation: CoreFamily, ImageImplementation: ImageFamily, HostImplementation: HostFamily, ConsumerImplementation: ConsumerFamily,
		SMBImplementation: SMBFamily, SignOnImplementation: SignOnFamily, ReplicationImplementation: ReplicationFamily, PhysicalRetirementImplementation: PhysicalRetirementFamily}
	for index, definition := range definitions {
		switch {
		case definition.Family != "":
		case definition.Kind == "MachineInstallProfile":
			definitions[index].Family = machine.TreeFamily
		default:
			definitions[index].Family = families[definition.Implementation]
		}
	}
	return reconciliation.NewPlan(verb, definitions)
}
