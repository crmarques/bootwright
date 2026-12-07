package v1alpha1

import "slices"

// AuthoredComparisonPaths names the API paths outside a capability's projected coverage.
func AuthoredComparisonPaths(kind Kind) ([]string, bool) {
	paths, found := authoredComparisonPaths[kind]
	return slices.Clone(paths), found
}

// These paths explicitly name each field or record left unobserved. A field with a
// capability-specific class has its own path here so the two cannot overlap.
// The API supplies the inert paths, including descriptions, independently.
var authoredComparisonPaths = map[Kind][]string{
	ArtifactServer: {
		"bindAddress", "endpoints", "image", "listeners", "machineRef", "management", "retention", "tls",
	},
	CephClient: {
		"access", "clusterRef", "filesystemRef", "poolRef", "subvolumeRef",
	},
	CephCluster: {
		"cephadm", "config", "distribution", "entitlementRef", "image", "images", "management",
		"managementGateway", "mgrModules", "networks", "nfsGanesha", "packageRepository", "packageRepositoryKey",
		"packageRepositoryProxy", "packageRepositoryTLSVerification", "packageRepositoryTrustBundleRef",
		"packageVersion", "registryProxy", "release", "security", "serviceBindings", "services", "topology",
	},
	CephConsumer: {
		"clusterRef", "dataFoundation", "externalDetails",
	},
	CephFilesystem: {
		"clusterRef", "dataPoolRefs", "mds", "mdsServiceRef", "metadataPoolRef", "subvolumeGroups",
	},
	CephNFSExport: {
		"clusterRef", "filesystemRef", "native", "objectUserRef", "serviceID", "subvolumeRef",
	},
	CephNVMeoFSubsystem: {
		"clusterRef", "hosts", "listeners", "namespaces", "nqn", "serviceRef",
	},
	CephObjectBucket: {
		"clusterRef", "objectGatewayRef", "ownerRef", "policy",
	},
	CephObjectGateway: {
		"authentication", "clusterRef", "endpoint", "pools", "realm", "serviceRef", "zone", "zoneGroup",
	},
	CephObjectUser: {
		"clusterRef", "displayName", "objectGatewayRef",
	},
	CephPlacementPolicy: {
		"clusterRef", "crushDeviceClass", "failureDomain", "replicated", "ruleName",
	},
	CephPool: {
		"application", "autoscale.bulk", "autoscale.mode", "autoscale.pgNumMax", "autoscale.pgNumMin",
		"autoscale.targetSizeBytes", "autoscale.targetSizeRatio", "clusterRef", "compression", "erasure",
		"mirroring", "nativeName", "placementPolicyRef", "quota.maxBytes", "quota.maxObjects",
		"replicated.minSize", "replicated.size", "role",
	},
	CephRBDImage: {
		"clusterRef", "dataPoolRef", "features", "poolRef", "sizeBytes",
	},
	CephReplication: {
		"clusterRef", "imageRefs", "peerClusterRef", "peerPoolRef", "poolRef", "type",
	},
	CephSMBResource: {
		"clusterRef", "filesystemRef", "ldapServerRef", "native", "resourceRefs", "secrets", "smbClusterRef",
		"subvolumeRef",
	},
	CephSignOn: {
		"access", "clusterRef", "native", "oidcProviderRef", "secrets",
	},
	CephSubvolume: {
		"clusterRef", "filesystemRef", "gid", "group", "mode", "poolLayoutRef", "sizeBytes", "uid",
	},
	ClusterAddonBinding: {
		"addonRefs", "afterRefs", "clusterRef", "packages", "profileRefs",
	},
	DNSServer: {
		"additionalIngressHosts", "address", "bindAddress", "endpoints", "forwardZones", "forwarders", "image",
		"implementation", "machineRef", "management", "port",
	},
	Environment: {
		"containerClusters", "controller", "defaults", "dependencyVersions", "domains", "lifecycle", "mirror",
		"remoteMachinesAccessKey", "sites[].name", "storageClusters",
	},
	InfraProvider: {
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
	Machine: {
		"access", "firewall", "hardware.bmc.address", "hardware.bmc.credentialsRef", "hardware.bmc.tls",
		"hardware.bmc.virtualMedia", "hardware.dataDisks", "hardware.firmware", "hardware.nics[].macAddress",
		"hardware.nics[].name", "hardware.nics[].segmentRef", "hardware.profileRef", "hardware.providerRef",
		"hardware.rootDisk", "network.addresses[].address", "network.addresses[].interface", "network.addresses[].name", "network.configRef", "network.inline",
		"network.installAddressRef", "network.interfaceMatches", "network.overrides", "os", "proxy", "site",
	},
	MachineInstallProfile: {
		"customizations", "installer", "ntp", "os.architecture", "os.family", "os.version", "proxy",
		"subscription", "updates",
	},
	NTPServer: {
		"address", "bindAddress", "endpoints", "image", "implementation", "machineRef", "management", "port",
		"upstreamSources",
	},
	Network: {
		"ipv4", "ipv6", "libvirt", "mtu", "provided", "sites", "vlan",
	},
	OpenShiftCluster: {
		"distribution", "install", "kubelet", "networking", "nodes[].bridgeInterfaces", "nodes[].fqdn",
		"nodes[].labels", "nodes[].machineRef", "nodes[].name", "nodes[].role", "nodes[].taints", "security",
	},
	Proxy: {
		"allowedDestinations", "bindAddress", "connection", "endpoints", "image", "implementation", "machineRef",
		"management", "port",
	},
	Registry: {
		"bindAddress", "credentialsRef", "endpoints", "image", "implementation", "machineRef", "management",
		"port", "tls", "tlsVerification", "trustBundleRef", "url",
	},
}
