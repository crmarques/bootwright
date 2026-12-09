package providedregistration

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (Capability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{{Kinds: []string{string(api.Machine)}, Target: string(api.Machine), Provision: machine.HardwareFamily, Rule: "the Machine itself, reached over SSH"}}
}
