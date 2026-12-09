package installation

import (
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate"
)

func MachineNeeds(artifacts string) []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		{Kinds: []string{Kind}, Target: "Machine", Provision: substrate.MachineFamily, Rule: "the Machine itself, realized by its substrate"},
		{Kinds: []string{Kind}, Target: "ArtifactServer", Provision: infrastructureservices.ManagedServiceFamily, Rule: artifacts},
		{Kinds: []string{Kind}, Target: "DNSServer", Provision: infrastructureservices.ManagedServiceFamily, Rule: "the `dns` selections of the Machine's network configuration"},
		{Kinds: []string{Kind}, Target: "NTPServer", Provision: infrastructureservices.ManagedServiceFamily, Fields: []string{"spec.os.install.ntp[].serverRef"}},
	}
}

func (c Capability) NeedClasses() []reconciliation.NeedClass {
	return append(append(MachineNeeds("the install profile's and the Machine's artifact endpoints"), RetirementNeeds(c.retirementPolicies)...),
		reconciliation.NeedClass{Kinds: []string{Kind}, Target: "Machine", Provision: EraseFamily, Rule: "the Machine itself, when a disk of `spec.hardware` declares an `onRemoval` other than `retain`"},
		reconciliation.NeedClass{Kinds: []string{Kind}, Target: "Machine", Provision: DiscoveryFamily, Rule: "the Machine itself, when its root disk is discovered before it installs"},
		reconciliation.NeedClass{Kinds: []string{Kind}, Target: TreeKind, Provision: TreeFamily, Fields: []string{"spec.os.install.profileRef"}, Rule: "realized when its package tree is hosted"})
}

func (TreeCapability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{{Kinds: []string{TreeKind}, Target: "ArtifactServer", Provision: infrastructureservices.ManagedServiceFamily,
		Fields: []string{"spec.installer.anaconda.packageSource.hostedTree.artifactServerEndpoint.serverRef", "spec.installer.anaconda.redfishVirtualMedia.artifactServerEndpoint.serverRef"}}}
}
