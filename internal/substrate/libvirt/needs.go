package libvirt

import (
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate"
)

func (c HostCapability) NeedClasses() []reconciliation.NeedClass {
	return append([]reconciliation.NeedClass{
		{Kinds: []string{HostKind}, Target: "Machine", Provision: machineref.HardwareFamily, Fields: []string{"spec.libvirt.machineRef"}, Rule: "when that Machine is provided and reached over SSH"},
	}, c.prerequisiteNeeds...)
}

func (MachineCapability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{MachineKind}, Target: HostKind, Provision: substrate.HostFamily, Fields: []string{"spec.hardware.providerRef"}, Rule: "and each other provider whose managed bridge carries the emulated BMC's bind address"},
		{Kinds: []string{MachineKind}, Target: MachineKind, Provision: machineref.FirewallPortGrantPrefix + "*", Rule: "the exact grant for an emulated BMC listener exposed on a managed firewall"},
		{Kinds: []string{MachineKind}, Target: "Registry", Provision: infrastructureservices.ManagedServiceFamily, Rule: "the managed image mirror its BMC pulls through"},
		{Kinds: []string{MachineKind}, Target: "Registry", Provision: infrastructureservices.MirrorFillFamily, Rule: "the managed image mirror its BMC pulls through"},
	}
}
