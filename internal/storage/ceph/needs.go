package ceph

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate"
)

func need(kinds []api.Kind, target api.Kind, provision string, fields []string, rule string) reconciliation.NeedClass {
	names := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		names = append(names, string(kind))
	}
	return reconciliation.NeedClass{Kinds: names, Target: string(target), Provision: provision, Fields: fields, Rule: rule}
}

func one(kind api.Kind) []api.Kind { return []api.Kind{kind} }

func (ImageCapability) NeedClasses() []reconciliation.NeedClass { return nil }

func (Capability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		need(one(api.CephCluster), api.CephCluster, HostFamily, nil, "the cluster's host blocks, which prepare its nodes first"),
		need(one(api.CephCluster), api.Machine, reconciliation.EveryBlock, []string{"spec.topology.nodes[].machineRef"}, ""),
		need(one(api.CephCluster), api.Machine, machine.HardwareFamily, nil, "each provided node Machine other than the controller, reached over SSH"),
		need(one(api.CephCluster), api.Machine, machine.FirewallListenerRestrictions, nil, "each Machine serving a restricted sign-on listener"),
		need(one(api.CephPool), api.CephPlacementPolicy, CoreFamily, []string{"spec.placementPolicyRef"}, ""),
		need(one(api.CephRBDImage), api.CephPool, CoreFamily, []string{"spec.poolRef", "spec.dataPoolRef"}, ""),
		need(one(api.CephFilesystem), api.CephPool, CoreFamily, []string{"spec.metadataPoolRef", "spec.dataPoolRefs[]"}, ""),
		need(one(api.CephSubvolume), api.CephFilesystem, CoreFamily, []string{"spec.filesystemRef"}, ""),
		need(one(api.CephClient), api.CephPool, CoreFamily, []string{"spec.poolRef"}, ""),
		need(one(api.CephClient), api.CephFilesystem, CoreFamily, []string{"spec.filesystemRef"}, ""),
		need(one(api.CephClient), api.CephSubvolume, CoreFamily, []string{"spec.subvolumeRef"}, ""),
		need(one(api.CephNFSExport), api.CephSubvolume, CoreFamily, []string{"spec.subvolumeRef"}, ""),
		need(one(api.CephNFSExport), api.CephFilesystem, CoreFamily, []string{"spec.filesystemRef"}, ""),
		need(one(api.CephNFSExport), api.CephObjectUser, CoreFamily, []string{"spec.objectUserRef"}, ""),
		need(one(api.CephNVMeoFSubsystem), api.CephRBDImage, CoreFamily, []string{"spec.namespaces[].imageRef"}, ""),
		need(one(api.CephObjectUser), api.CephObjectGateway, CoreFamily, []string{"spec.objectGatewayRef"}, ""),
		need(one(api.CephObjectBucket), api.CephObjectUser, CoreFamily, []string{"spec.ownerRef"}, ""),
		need(one(api.CephObjectGateway), api.CephPool, CoreFamily, []string{"spec.pools.indexPoolRef", "spec.pools.dataPoolRef", "spec.pools.dataExtraPoolRef"}, ""),
		need([]api.Kind{api.CephCluster, api.CephObjectGateway}, api.CephCluster, IngressOverrideFacet, nil, "the monitoring unit that prepares the ingress template, when monitoring is declared and the block includes an ingress or runs the management gateway"),
		need([]api.Kind{api.CephCluster, api.CephPool, api.CephRBDImage, api.CephFilesystem, api.CephSubvolume, api.CephClient, api.CephObjectGateway, api.CephObjectUser, api.CephObjectBucket, api.CephNFSExport, api.CephNVMeoFSubsystem},
			api.CephCluster, ImageFamily, nil, "the cluster's container image, which every storage block but a placement policy runs"),
	}
}

func (ConsumerCapability) NeedClasses() []reconciliation.NeedClass {
	kinds := one(api.CephConsumer)
	return []reconciliation.NeedClass{
		need(kinds, api.CephCluster, RootFacet, []string{"spec.clusterRef"}, "its cluster's proved identity"),
		need(kinds, api.CephCluster, ImageFamily, []string{"spec.clusterRef"}, "its cluster's container image"),
		need(kinds, api.CephPool, CoreFamily, []string{"spec.dataFoundation.rbdPoolRef"}, ""),
		need(kinds, api.CephFilesystem, CoreFamily, []string{"spec.dataFoundation.filesystemRef"}, ""),
		need(kinds, api.CephObjectGateway, CoreFamily, []string{"spec.dataFoundation.objectGatewayRef"}, ""),
		need(kinds, api.DNSServer, infrastructureservices.GatewayNameProvisionPrefix+"*", nil, "each managed DNS server publishing the object gateway's endpoint name"),
		need(kinds, api.CephCluster, UnitFacet(ServiceUnit{Type: "monitoring"}), nil, "the cluster's monitoring units"),
	}
}

func (HostCapability) NeedClasses() []reconciliation.NeedClass {
	kinds := one(api.CephCluster)
	return []reconciliation.NeedClass{
		need(kinds, api.Machine, reconciliation.EveryBlock, []string{"spec.topology.nodes[].machineRef"}, "every block of its own node when Bootwright installs it"),
		need(kinds, api.Machine, machine.HostPresentPrefix+"*", nil, "the presence proof of each physical peer and the SSH hardware claim of a provided peer"),
		need(kinds, api.Machine, machine.InstallFamily, nil, "each physical peer whose OS installation requires it off before Linux is ready"),
		need(kinds, api.MachineInstallProfile, machine.TreeFamily, nil, "each node Machine's `spec.os.install.profileRef`"),
		need(kinds, api.Machine, machine.HardwareFamily, nil, "each provided node Machine other than the controller, reached over SSH"),
		need(kinds, api.Machine, machine.FirewallFamily, nil, "each provided node Machine that declares an SSH firewall"),
		need(kinds, api.CephCluster, ImageFamily, nil, "the cluster's container image"),
		need(kinds, api.CephCluster, PhysicalRetirementFamily, nil, "the cluster's retirement record, when a node is physical"),
	}
}

func (PhysicalRetirementCapability) NeedClasses() []reconciliation.NeedClass {
	return []reconciliation.NeedClass{
		need(one(api.CephCluster), api.Machine, substrate.MachineFamily, []string{"spec.topology.nodes[].machineRef"}, ""),
		need(one(api.CephCluster), api.Machine, machine.DiscoveryFamily, nil, "each physical node whose declared discovery supplies retirement inventory"),
	}
}

func (PhysicalRetirementCapability) RetirementNeed() reconciliation.NeedClass {
	return need(nil, api.CephCluster, PhysicalRetirementFamily, nil, "a storage cluster whose retirement releases this physical Machine first")
}

func (ReplicationCapability) NeedClasses() []reconciliation.NeedClass {
	kinds := one(api.CephReplication)
	return []reconciliation.NeedClass{
		need(kinds, api.CephPool, CoreFamily, []string{"spec.poolRef", "spec.peerPoolRef"}, ""),
		need(kinds, api.CephRBDImage, CoreFamily, []string{"spec.imageRefs[]"}, ""),
		need(kinds, api.CephCluster, RootFacet, nil, "the clusters of both of its pools"),
		need(kinds, api.CephCluster, ImageFamily, nil, "both clusters' container images"),
		need(kinds, api.CephCluster, UnitFacet(ServiceUnit{Type: "rbd-mirror"}), nil, "the secondary cluster's mirroring unit"),
	}
}

func (SMBCapability) NeedClasses() []reconciliation.NeedClass {
	kinds := one(api.CephSMBResource)
	return []reconciliation.NeedClass{
		need(kinds, api.CephSMBResource, SMBFamily, []string{"spec.smbClusterRef", "spec.resourceRefs[]"}, ""),
		need(kinds, api.CephSubvolume, CoreFamily, []string{"spec.subvolumeRef"}, ""),
		need(kinds, api.CephFilesystem, CoreFamily, []string{"spec.filesystemRef"}, ""),
		need(kinds, api.CephCluster, RootFacet, []string{"spec.clusterRef"}, ""),
		need(kinds, api.CephCluster, ImageFamily, nil, "its cluster's container image"),
		need(kinds, api.CephCluster, SettingsFacet, nil, "its cluster's settings"),
	}
}

func (SignOnCapability) NeedClasses() []reconciliation.NeedClass {
	kinds := one(api.CephSignOn)
	return []reconciliation.NeedClass{
		need(kinds, api.CephCluster, RootFacet, []string{"spec.clusterRef"}, ""),
		need(kinds, api.CephCluster, ImageFamily, nil, "its cluster's container image"),
		need(kinds, api.CephCluster, UnitFacet(ServiceUnit{Type: "mgmt-gateway"}), nil, "its cluster's management gateway unit"),
		need(kinds, api.CephCluster, SettingsFacet, nil, "its cluster's settings, when it declares any"),
		need(kinds, api.Machine, machine.FirewallListenerRestrictions, nil, "each Machine serving a restricted listener of its cluster"),
	}
}
