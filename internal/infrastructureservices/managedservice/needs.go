package managedservice

import (
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate"
)

func (s Service[R, E]) NeedClasses() []reconciliation.NeedClass {
	kinds := []string{s.port.Kind}
	return []reconciliation.NeedClass{
		{Kinds: kinds, Target: "InfraProvider", Provision: substrate.HostFamily, Rule: "the provider whose libvirt bridge carries the service's address"},
		{Kinds: kinds, Target: "Machine", Provision: machine.InstallFamily, Fields: []string{"spec.machineRef"}, Rule: "if installed"},
		{Kinds: kinds, Target: "Machine", Provision: machine.HardwareFamily, Fields: []string{"spec.machineRef"}, Rule: "over SSH"},
		{Kinds: kinds, Target: "Machine", Provision: machine.FirewallFamily, Fields: []string{"spec.machineRef"}, Rule: "when that Machine's firewall is managed and the service answers on an address other than loopback"},
		{Kinds: kinds, Target: "Registry", Provision: infrastructureservices.ManagedServiceFamily, Rule: "the managed image mirror it pulls a public image through"},
		{Kinds: kinds, Target: "Registry", Provision: infrastructureservices.MirrorFillFamily, Rule: "the managed image mirror it pulls a public image through"},
	}
}
