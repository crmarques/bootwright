package agentinstall

import (
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate"
)

func (MediaCapability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{Kind}, Target: "ArtifactServer", Provision: infrastructureservices.ManagedServiceFamily, Fields: []string{"spec.install.agent.redfishVirtualMedia.artifactServerEndpoint.serverRef"}},
		{Kinds: []string{Kind}, Target: "Proxy", Provision: infrastructureservices.ManagedServiceFamily, Fields: []string{"spec.install.proxy.proxyRef"}},
		{Kinds: []string{Kind}, Target: Kind, Provision: infrastructureservices.MirrorFillFamily, Rule: "its release copy"},
		{Kinds: []string{Kind}, Target: "Machine", Provision: substrate.MachineFamily, Rule: "each node Machine whose root device hint names a volume its substrate creates"},
		{Kinds: []string{Kind}, Target: "Machine", Provision: reconciliation.PhysicalEraseFamily, Rule: "each bare-metal node Machine whose erase policy the media must respect"},
	}
}

func (InstallCapability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{Kind}, Target: Kind, Provision: MediaFamily, Rule: "the cluster's own discovery image"},
		{Kinds: []string{Kind}, Target: "Machine", Provision: substrate.MachineFamily, Fields: []string{"spec.nodes[].machineRef"}, Rule: "each virtual node's realized substrate"},
		{Kinds: []string{Kind}, Target: "Machine", Provision: machine.HostPresentPrefix + "*", Fields: []string{"spec.nodes[].machineRef"}, Rule: "each physical node's presence proof"},
		{Kinds: []string{Kind}, Target: "Machine", Provision: reconciliation.PhysicalEraseFamily, Rule: "each bare-metal node Machine with a disk whose `onRemoval` is not `retain`"},
		{Kinds: []string{Kind}, Target: "Machine", Provision: machine.DiscoveryFamily, Rule: "the Linux preflight result of each node that declares it"},
		{Kinds: []string{Kind}, Target: "DNSServer", Provision: infrastructureservices.ManagedServiceFamily, Rule: "the `dns` selections of the controller and each node's network configuration"},
		{Kinds: []string{Kind}, Target: "NTPServer", Provision: infrastructureservices.ManagedServiceFamily, Fields: []string{"spec.install.ntp[].serverRef"}},
		{Kinds: []string{Kind}, Target: "Proxy", Provision: infrastructureservices.ManagedServiceFamily, Fields: []string{"spec.install.proxy.proxyRef"}},
	}
}
