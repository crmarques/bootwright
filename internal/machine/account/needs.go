package account

import (
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (Capability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{{Kinds: []string{Kind}, Target: Kind, Provision: machine.HardwareFamily, Rule: "the Machine itself, reached over SSH"}}
}
