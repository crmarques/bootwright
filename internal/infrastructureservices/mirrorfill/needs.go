package mirrorfill

import (
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (Files) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{Kind}, Target: Kind, Provision: managedservice.Family, Rule: "the mirror it fills"},
		{Kinds: []string{Kind}, Target: "Machine", Provision: machine.InstallFamily, Fields: []string{"spec.machineRef"}, Rule: "if installed"},
	}
}

func (c fill[R, E]) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{c.kind}, Target: ImagesKind, Provision: managedservice.Family, Rule: "the image mirror it fills"},
		{Kinds: []string{c.kind}, Target: "Machine", Provision: machine.InstallFamily, Rule: "the image mirror's `spec.machineRef`, if installed"},
	}
}
