package providedupdate

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (Capability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{string(api.Machine)}, Target: string(api.Machine), Provision: machine.HardwareFamily, Rule: "the Machine itself, reached over SSH"},
		{Kinds: []string{string(api.Machine)}, Target: string(api.MachineInstallProfile), Provision: machine.TreeFamily, Fields: []string{"spec.os.provided.updates.pin.packageTree.profileRef"}, Rule: "realized when its package tree is hosted"},
	}
}
