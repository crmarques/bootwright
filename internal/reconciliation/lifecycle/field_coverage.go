package lifecycle

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// AuthoredFieldCoverage classifies the rest of a kind's declared comparison
// paths as unobserved. A capability supplies its observed and proved fields or
// a more specific reason as exact kind and path overrides.
func AuthoredFieldCoverage(kind api.Kind, classified ...FieldCoverage) []FieldCoverage {
	fields := slices.Clone(classified)
	paths, authored := authoredComparisonPaths[kind]
	if !authored {
		return fields
	}
	fields = append(fields, FieldCoverage{
		Kind: kind, Path: "metadata.labels", Class: CoverageUnobserved,
		Reason: "labels come from desired state",
	})
	for _, suffix := range paths {
		path := "spec." + suffix
		if !slices.ContainsFunc(classified, func(field FieldCoverage) bool { return field.Kind == kind && field.Path == path }) {
			fields = append(fields, FieldCoverage{Kind: kind, Path: path, Class: CoverageUnobserved, Reason: "projector not built"})
		}
	}
	return fields
}

// These paths explicitly name each field or record left unobserved. A field with a
// capability-specific class has its own path here so the two cannot overlap.
// The API supplies the inert paths, including descriptions, independently.
var authoredComparisonPaths = map[api.Kind][]string{
	api.ArtifactServer: {
		"bindAddress", "endpoints", "image", "listeners", "machineRef", "management", "retention", "tls",
	},
	api.CephClient: {
		"access", "clusterRef", "filesystemRef", "poolRef", "subvolumeRef",
	},
	api.CephCluster: {
		"cephadm", "config", "distribution", "entitlementRef", "image", "images", "management",
		"managementGateway", "mgrModules", "networks", "nfsGanesha", "packageRepository", "packageRepositoryKey",
		"packageRepositoryProxy", "packageRepositoryTLSVerification", "packageRepositoryTrustBundleRef",
		"packageVersion", "registryProxy", "release", "security", "serviceBindings", "services", "topology",
	},
	api.CephConsumer: {
		"clusterRef", "dataFoundation", "externalDetails",
	},
	api.CephFilesystem: {
		"clusterRef", "dataPoolRefs", "mds", "mdsServiceRef", "metadataPoolRef", "subvolumeGroups",
	},
	api.CephNFSExport: {
		"clusterRef", "filesystemRef", "native", "objectUserRef", "serviceID", "subvolumeRef",
	},
	api.CephNVMeoFSubsystem: {
		"clusterRef", "hosts", "listeners", "namespaces", "nqn", "serviceRef",
	},
	api.CephObjectBucket: {
		"clusterRef", "objectGatewayRef", "ownerRef", "policy",
	},
	api.CephObjectGateway: {
		"authentication", "clusterRef", "endpoint", "pools", "realm", "serviceRef", "zone", "zoneGroup",
	},
	api.CephObjectUser: {
		"clusterRef", "displayName", "objectGatewayRef",
	},
	api.CephPlacementPolicy: {
		"clusterRef", "crushDeviceClass", "failureDomain", "replicated", "ruleName",
	},
	api.CephPool: {
		"application", "autoscale.bulk", "autoscale.mode", "autoscale.pgNumMax", "autoscale.pgNumMin",
		"autoscale.targetSizeBytes", "autoscale.targetSizeRatio", "clusterRef", "compression", "erasure",
		"mirroring", "nativeName", "placementPolicyRef", "quota.maxBytes", "quota.maxObjects",
		"replicated.minSize", "replicated.size", "role",
	},
	api.CephRBDImage: {
		"clusterRef", "dataPoolRef", "features", "poolRef", "sizeBytes",
	},
	api.CephReplication: {
		"clusterRef", "imageRefs", "peerClusterRef", "peerPoolRef", "poolRef", "type",
	},
	api.CephSMBResource: {
		"clusterRef", "filesystemRef", "ldapServerRef", "native", "resourceRefs", "secrets", "smbClusterRef",
		"subvolumeRef",
	},
	api.CephSignOn: {
		"access", "clusterRef", "native", "oidcProviderRef", "secrets",
	},
	api.CephSubvolume: {
		"clusterRef", "filesystemRef", "gid", "group", "mode", "poolLayoutRef", "sizeBytes", "uid",
	},
	api.ClusterAddonBinding: {
		"addonRefs", "afterRefs", "clusterRef", "packages", "profileRefs",
	},
	api.DNSServer: {
		"additionalIngressHosts", "address", "bindAddress", "endpoints", "forwardZones", "forwarders", "image",
		"implementation", "machineRef", "management", "port",
	},
	api.Environment: {
		"containerClusters", "controller", "defaults", "dependencyVersions", "domains", "lifecycle", "mirror",
		"remoteMachinesAccessKey", "sites[].name", "storageClusters",
	},
	api.InfraProvider: {
		"baremetal", "kubevirt.hostClusterRef", "kubevirt.kubeconfigRef", "kubevirt.machineProfiles[].cpu",
		"kubevirt.machineProfiles[].diskGiB", "kubevirt.machineProfiles[].memoryMiB",
		"kubevirt.machineProfiles[].name", "kubevirt.machineProfiles[].templateSnapshotRef",
		"kubevirt.machineProfiles[].tpm", "kubevirt.namespace", "kubevirt.storageClassRef",
		"libvirt.bmcEmulation", "libvirt.capacityReserve", "libvirt.machineProfiles[].cpu",
		"libvirt.machineProfiles[].dataDisks[].media", "libvirt.machineProfiles[].dataDisks[].name",
		"libvirt.machineProfiles[].dataDisks[].sizeGiB", "libvirt.machineProfiles[].diskGiB",
		"libvirt.machineProfiles[].memoryMiB", "libvirt.machineProfiles[].name", "libvirt.machineProfiles[].tpm",
		"libvirt.machineRef", "libvirt.uri", "segments[].baremetal", "segments[].kubevirt", "segments[].libvirt",
		"segments[].mtu", "segments[].name", "segments[].taggedNetworkRefs", "segments[].untaggedNetworkRef",
		"segments[].vsphere", "vsphere",
	},
	api.Machine: {
		"access", "firewall", "hardware.bmc.address", "hardware.bmc.credentialsRef", "hardware.bmc.tls",
		"hardware.bmc.virtualMedia", "hardware.dataDisks", "hardware.firmware", "hardware.nics[].macAddress",
		"hardware.nics[].name", "hardware.nics[].segmentRef", "hardware.profileRef", "hardware.providerRef",
		"hardware.rootDisk", "network.addresses[].address", "network.addresses[].interface", "network.addresses[].name", "network.configRef", "network.inline",
		"network.installAddressRef", "network.interfaceMatches", "network.overrides", "os", "proxy", "site",
	},
	api.MachineInstallProfile: {
		"customizations", "installer", "ntp", "os.architecture", "os.family", "os.version", "proxy",
		"subscription", "updates",
	},
	api.NTPServer: {
		"address", "bindAddress", "endpoints", "image", "implementation", "machineRef", "management", "port",
		"upstreamSources",
	},
	api.Network: {
		"ipv4", "ipv6", "libvirt", "mtu", "provided", "sites", "vlan",
	},
	api.OpenShiftCluster: {
		"distribution", "install", "kubelet", "networking", "nodes[].bridgeInterfaces", "nodes[].fqdn",
		"nodes[].labels", "nodes[].machineRef", "nodes[].name", "nodes[].role", "nodes[].taints", "security",
	},
	api.Proxy: {
		"allowedDestinations", "bindAddress", "connection", "endpoints", "image", "implementation", "machineRef",
		"management", "port",
	},
	api.Registry: {
		"bindAddress", "credentialsRef", "endpoints", "image", "implementation", "machineRef", "management",
		"port", "tls", "tlsVerification", "trustBundleRef", "url",
	},
}
