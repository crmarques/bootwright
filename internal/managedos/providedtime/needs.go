package providedtime

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func (Capability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{string(api.Machine)}, Target: string(api.Machine), Provision: machine.HardwareFamily, Rule: "the Machine itself, reached over SSH"},
		{Kinds: []string{string(api.Machine)}, Target: string(api.NTPServer), Provision: infrastructureservices.ManagedServiceFamily, Fields: []string{"spec.os.provided.ntp[].serverRef"}},
	}
}
