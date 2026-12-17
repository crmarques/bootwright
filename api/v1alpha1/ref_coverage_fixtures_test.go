package v1alpha1

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// extendCorpus adds documents and edits decoded objects of a base corpus.
func extendCorpus(t *testing.T, base refCorpus, name string, extra map[string][]byte, edit func(index map[string]Object) ([]Object, []string)) refCorpus {
	t.Helper()
	b, err := ResolveBlueprint(base.files)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var added []Object
	var drop []string
	if edit != nil {
		added, drop = edit(objectIndex(b.Objects))
	}
	grouped := map[string][]byte{}
	for _, o := range b.Objects {
		if slices.Contains(drop, o.Identity()) {
			continue
		}
		data, err := o.YAML()
		if err != nil {
			t.Fatal(err)
		}
		file := b.File(o.Identity())
		grouped[file] = append(append(grouped[file], "---\n"...), data...)
	}
	files := maps.Clone(extra)
	if files == nil {
		files = map[string][]byte{}
	}
	maps.Copy(files, grouped)
	for _, o := range added {
		data, err := o.YAML()
		if err != nil {
			t.Fatal(err)
		}
		files["added/"+string(o.Kind)+"-"+o.Metadata.Name+".yaml"] = data
	}
	return refCorpus{name, files, base.docs}
}

func cephExtras(t *testing.T, base refCorpus) refCorpus {
	t.Helper()
	cluster := "clusterRef: ceph-stretch\n"
	extra := map[string][]byte{
		"x/policy.yaml":  namedWire(CephPlacementPolicy, "ssd", cluster+"crushDeviceClass: ssd"),
		"x/ssdpool.yaml": namedWire(CephPool, "ssd-pool", cluster+"role: rbd\nplacementPolicyRef: ssd"),
		"x/archive.yaml": namedWire(CephPool, "archive", cluster+"role: cephfsData"),
		"x/rgwidx.yaml":  namedWire(CephPool, "rgw-index", cluster+"role: rgw"),
		"x/rgwext.yaml":  namedWire(CephPool, "rgw-extra", cluster+"role: rgw"),
		"x/volume.yaml":  namedWire(CephSubvolume, "vol1", cluster+"filesystemRef: cephfs\ngroupRef: csi\npoolLayoutRef: archive"),
		"x/disk.yaml":    namedWire(CephRBDImage, "disk1", cluster+"poolRef: rbd\ndataPoolRef: ssd-pool\nsizeBytes: 1048576"),
		"x/c1.yaml":      namedWire(CephClient, "pool-reader", cluster+"poolRef: rbd\naccess: readOnly"),
		"x/c2.yaml":      namedWire(CephClient, "fs-reader", cluster+"filesystemRef: cephfs\naccess: readOnly"),
		"x/c3.yaml":      namedWire(CephClient, "vol-reader", cluster+"subvolumeRef: vol1\naccess: readOnly"),
		"x/nfs.yaml": namedWire(CephNFSExport, "homes", cluster+`serviceRef: nfs.homes
filesystemRef: cephfs
native:
  pseudo: /homes
  path: /homes
  protocols:
    - 4
  transports:
    - TCP`),
		"x/meta2.yaml": namedWire(CephPool, "meta2", cluster+"role: cephfsMetadata"),
		"x/data2.yaml": namedWire(CephPool, "data2", cluster+"role: cephfsData"),
		"x/fs2.yaml":   namedWire(CephFilesystem, "cephfs2", cluster+"metadataPoolRef: meta2\ndefaultDataPoolRef: data2"),
		"x/vol2.yaml":  namedWire(CephSubvolume, "vol2", cluster+"filesystemRef: cephfs2"),
		"x/smbpw.yaml": namedWire(Secret, "smb-password", "type: usernamePassword"),
		"x/nfsvol.yaml": namedWire(CephNFSExport, "voldata", cluster+`serviceRef: nfs.homes
subvolumeRef: vol1
native:
  pseudo: /vol
  path: /vol
  protocols:
    - 4
  transports:
    - TCP`),
		"x/smbcluster.yaml": namedWire(CephSMBResource, "users", cluster+`native:
  resource_type: ceph.smb.cluster
  cluster_id: users
  domain_settings:
    join_sources:
      - ref: acct`),
		"x/smbauth.yaml": namedWire(CephSMBResource, "acct", cluster+`native:
  resource_type: ceph.smb.join.auth
  auth_id: acct
  auth:
    username: admin

secrets:
  - path: /auth/password
    secretRef: smb-password
    part: password`),
		"x/smbshare.yaml": namedWire(CephSMBResource, "home", cluster+`smbClusterRef: users
filesystemRef: cephfs2
native:
  resource_type: ceph.smb.share
  cluster_id: users
  share_id: home
  cephfs:
    volume: cephfs2`),
		"x/smbshare2.yaml": namedWire(CephSMBResource, "volshare", cluster+`smbClusterRef: users
subvolumeRef: vol2
native:
  resource_type: ceph.smb.share
  cluster_id: users
  share_id: volshare
  cephfs:
    volume: cephfs2`),
		"x/nvme.yaml": namedWire(CephNVMeoFSubsystem, "block", cluster+`serviceRef: nvmeof.block
nqn: nqn.2016-06.io.spdk:block
hosts:
  - nqn.2014-08.org.example:host
namespaces:
  - nsid: 1
    imageRef: disk1`),
	}
	return extendCorpus(t, base, "ceph-extras", extra, func(index map[string]Object) ([]Object, []string) {
		c := index["CephCluster/ceph-stretch"].Spec.(*CephClusterSpec)
		c.Orchestration.Services = append(c.Orchestration.Services,
			map[string]any{"service_type": "mds", "service_id": "cephfs2", "placement": map[string]any{"label": "osd"}},
			map[string]any{"service_type": "nfs", "service_id": "homes", "placement": map[string]any{"label": "osd"}},
			map[string]any{"service_type": "nvmeof", "service_id": "block", "placement": map[string]any{"label": "osd"}, "spec": map[string]any{"pool": "rbd"}})
		c.Topology.Stretch = nil
		c.AuxiliaryImages["samba"], c.AuxiliaryImages["samba_metrics"] = "samba:v1", "samba-metrics:v1"
		c.Networking.EgressProfileRef = "platform"
		fs := index["CephFilesystem/cephfs"].Spec.(*CephFilesystemSpec)
		fs.AdditionalDataPoolRefs = []string{"archive"}
		fs.SubvolumeGroups[0].PoolLayoutRef = "archive"
		gw := index["CephObjectGateway/rgw-default"].Spec.(*CephObjectGatewaySpec)
		gw.Pools.IndexPoolRef, gw.Pools.DataExtraPoolRef = "rgw-index", "rgw-extra"
		return nil, nil
	})
}

func serviceExtras(t *testing.T, base refCorpus) refCorpus {
	t.Helper()
	extra := map[string][]byte{
		"x/ca.yaml":        namedWire(Secret, "x-ca", "type: caBundle"),
		"x/cred.yaml":      namedWire(Secret, "x-cred", "type: usernamePassword"),
		"x/proxycred.yaml": namedWire(Secret, "x-proxy-cred", "type: usernamePassword"),
		"x/pull.yaml":      namedWire(Secret, "x-cred2", "type: usernamePassword"),
		"x/tls.yaml":       namedWire(Secret, "x-tls", "type: tlsCertificate"),
		"x/bread.yaml":     namedWire(Secret, "x-binding-read", "type: token"),
		"x/read.yaml":      namedWire(Secret, "x-read", "type: token"),
		"x/write.yaml":     namedWire(Secret, "x-write", "type: token"),
		"x/registry.yaml": namedWire(Registry, "x-registry", `managed:
  machineRef: controller
  pullCredentialsRef: x-cred2
  credentialsRef: x-cred
  trustBundleRef: x-ca

  endpoints:
    - name: main
      addressRef: ip

  tls:
    secretRef: x-tls`),
		"x/mirror.yaml": namedWire(Registry, "x-mirror", `external:
  url: https://mirror.example.test

  tls:
    verification: verified
    trustBundleRef: x-ca`),
		"x/proxy.yaml": namedWire(Proxy, "x-proxy", `managed:
  machineRef: controller
  image: registry.example.test/squid@sha256:0000000000000000000000000000000000000000000000000000000000000001
  imageCredentialsRef: x-proxy-cred
  imageTrustBundleRef: x-ca

  endpoints:
    - name: main
      addressRef: ip`),
		"x/artifacts.yaml": namedWire(ArtifactServer, "x-artifacts", `machineRef: controller
image: registry.example.test/nginx@sha256:0000000000000000000000000000000000000000000000000000000000000001
imageCredentialsRef: x-proxy-cred
imageTrustBundleRef: x-ca

tls:
  secretRef: x-tls

endpoints:
  - name: main
    addressRef: ip`),
		"x/egress.yaml": namedWire(EgressProfile, "x-egress", "proxyRef: x-proxy\nendpointRef: main"),
		"x/external.yaml": namedWire(Proxy, "x-external-proxy", `external:
  httpProxy: http://proxy.example.test:3128
  credentialsRef: x-proxy-cred

  tls:
    verification: verified
    trustBundleRef: x-ca`),
		"x/image.yaml": namedWire(MachineImage, "x-image", "url: https://images.example.test/x.iso\nsha256: \"0000000000000000000000000000000000000000000000000000000000000001\"\ntrustBundleRef: x-ca"),
		"x/git.yaml": namedWire(GitServer, "x-git", `external:
  url: https://git.example.test:8443
  readCredentialsRef: x-read
  writeCredentialsRef: x-write
  trustBundleRef: x-ca`),
		"x/lb.yaml": namedWire(LoadBalancer, "x-lb", `bindAddresses:
  - name: api
    address: 192.0.2.78

  - name: ingress
    address: 192.0.2.79`),
		"x/binding.yaml": namedWire(GitOpsBinding, "x-binding", `repositoryRef: x-repo
engineRef: argocd
readCredentialsRef: x-binding-read

access:
  admin: true

destination:
  kind: OpenShiftCluster
  names:
    - hub-east

initialSyncPolicy:
  selfHeal: true
  prune: false`),
		"x/repo.yaml": namedWire(GitRepository, "x-repo", "serverRef: x-git\nproject: group/project"),
	}
	return extendCorpus(t, base, "service-extras", extra, func(index map[string]Object) ([]Object, []string) {
		index["OIDCProvider/ceph-oidc"].Spec.(*OIDCProviderSpec).TrustBundleRef = "x-ca"
		c := index["CephCluster/ceph-stretch"].Spec.(*CephClusterSpec)
		c.Sources.PackageRepository = &PackageRepository{URL: "https://packages.example.test/ceph", TrustBundleRef: "x-ca"}
		for _, o := range index {
			if p, ok := o.Spec.(*MachineInstallProfileSpec); ok {
				p.EgressProfileRef = "platform"
			}
		}
		host := index["BareMetalHost/ceph-dc1-01"].Spec.(*BareMetalHostSpec)
		host.BMC.CredentialsRef = "ceph-bmc-credentials"
		provider := index["MachineProvider/ceph-bare-metal"].Spec.(*MachineProviderSpec)
		provider.Baremetal.Defaults.BMC.TLS = &BMCTrust{TrustBundleRef: "ceph-bmc-ca-bundle"}
		m := index["Machine/ceph-dc1-01"].Spec.(*MachineSpec)
		m.Hardware.MaintenanceImageRef = "rhel-boot"
		m.Network.InterfaceMatches = []InterfaceMatch{{Interface: "ens65f0", NICRef: "ens65f0"}}
		east := index["OpenShiftCluster/hub-east"].Spec.(*OpenShiftClusterSpec)
		east.Install.AdditionalTrustBundleRefs = []string{"x-ca"}
		east.Install.Registries.Sources[0].EndpointRef = "main"
		east.Install.Registries.Sources[0].RegistryRef = "x-registry"
		east.Install.Registries.Sources[0].Mirrors = []RegistryLocation{{RegistryRef: "x-registry", EndpointRef: "main", RepositoryPrefix: "mirror"}}
		east.Install.Endpoints = &OpenShiftEndpoints{
			API:     &OpenShiftEndpoint{Source: &OpenShiftEndpointSource{Type: "loadBalancer", LoadBalancerRef: "x-lb", BindAddressRef: "api"}},
			Ingress: &OpenShiftEndpoint{Source: &OpenShiftEndpointSource{Type: "loadBalancer", LoadBalancerRef: "x-lb", BindAddressRef: "ingress"}},
		}
		east.Install.Platform = &OpenShiftPlatform{None: &struct{}{}}
		binding := index["AddonBinding/platform-apps"].Spec.(*AddonBindingSpec)
		binding.DependsOn.AllTargetRefs = []string{"cert-manager"}
		return nil, nil
	})
}

// cloneObject copies a decoded object under new names and addresses.
func cloneObject(t *testing.T, o Object, replace *strings.Replacer) Object {
	t.Helper()
	data, err := o.YAML()
	if err != nil {
		t.Fatal(err)
	}
	objects, err := Decode([]byte(replace.Replace(string(data))))
	if err != nil {
		t.Fatal(err)
	}
	return objects[0]
}

func vsphereExtras(t *testing.T, base refCorpus) refCorpus {
	t.Helper()
	extra := map[string][]byte{
		"x/vcred.yaml": namedWire(Secret, "v-cred", "type: usernamePassword"),
		"x/vca.yaml":   namedWire(Secret, "v-ca", "type: caBundle"),
		"x/provider.yaml": namedWire(MachineProvider, "x-vsphere", `vsphere:
  vcenters:
    - name: main
      server: vc.example.test
      credentialsRef: v-cred
      trustBundleRef: v-ca

  placements:
    - name: compute
      vCenterRef: main
      datacenter: /dc
      computeCluster: /dc/host/compute
      resourcePool: /dc/host/compute/Resources
      datastore: /dc/datastore/fast
      folder: /dc/vm/workloads

  machineProfiles:
    - name: master
      cpu: 8
      memoryMiB: 32768
      diskGiB: 120
      placementRef: compute

  networkAttachments:
    - name: machine
      untaggedNetworkRef: machine-east
      portgroup: machine-east

    - name: ceph-public
      untaggedNetworkRef: ceph-public
      portgroup: ceph-public`),
	}
	return extendCorpus(t, base, "vsphere-extras", extra, func(index map[string]Object) ([]Object, []string) {
		rename := strings.NewReplacer("hub-east", "x-vs",
			"address: 192.0.2.88", "address: 192.0.2.94", "address: 192.0.2.89", "address: 192.0.2.95", "address: 192.0.2.90", "address: 192.0.2.96",
			"address: 198.51.100.41", "address: 198.51.100.47", "address: 198.51.100.42", "address: 198.51.100.48", "address: 198.51.100.43", "address: 198.51.100.49",
			"address: 192.0.2.76", "address: 192.0.2.97", "address: 192.0.2.77", "address: 192.0.2.98",
			"kubevirt-ocp-east", "x-vsphere", "profileRef: master", "profileRef: master", "platform: kubevirt", "platform: vsphere",
			"attachmentRef: virtual-cluster-machine", "attachmentRef: machine", "attachmentRef: virtual-cluster-ceph-public", "attachmentRef: ceph-public")
		added := []Object{cloneObject(t, index["Secret/hub-east-cluster-admin-ssh-key"], rename)}
		for _, n := range []string{"hub-east-master-01", "hub-east-master-02", "hub-east-master-03"} {
			added = append(added, cloneObject(t, index["Machine/"+n], rename))
		}
		cluster := cloneObject(t, index["OpenShiftCluster/hub-east"], rename)
		cluster.Metadata.Labels = nil
		spec := cluster.Spec.(*OpenShiftClusterSpec)
		spec.Nodes = spec.Nodes[:3]
		spec.Install.Platform = &OpenShiftPlatform{VSphere: &struct{}{}}
		spec.Access = &OpenShiftAccess{VCenterCredentials: []VCenterCredential{{ProviderRef: "x-vsphere", VCenterRef: "main", CredentialsRef: "v-cred2"}}}
		return append(added, cluster, cloneObject(t, Object{APIVersion: APIVersion, Kind: Secret, Metadata: Metadata{Name: "v-cred2"}, Spec: &SecretSpec{Type: "usernamePassword"}}, strings.NewReplacer())), nil
	})
}

func libvirtExtras(t *testing.T, base refCorpus) refCorpus {
	t.Helper()
	return extendCorpus(t, base, "libvirt-extras", map[string][]byte{
		"x/trunk.yaml": namedWire(Network, "trunk", `vlan: 33

ipv4:
  cidr: 198.51.100.192/26
  gateway: 198.51.100.193

libvirt:
  providerRef: virtualization
  bridge: bw-trunk
  forward: none

  taggedNetworkRefs:
    - data`),
	}, nil)
}

// cephReplication splits the storage hosts into two clusters and mirrors
// pools and an image between them.
func cephReplication(t *testing.T, base refCorpus) refCorpus {
	t.Helper()
	return extendCorpus(t, base, "ceph-replication", nil, func(index map[string]Object) ([]Object, []string) {
		c := index["CephCluster/ceph-stretch"].Spec.(*CephClusterSpec)
		c.Topology.Stretch = nil
		peer := *c
		hosts := c.Topology.Hosts
		peer.Topology.Hosts = slices.Clone(hosts[3:6])
		peer.Topology.BootstrapMachineRef = peer.Topology.Hosts[0].MachineRef
		c.Topology.Hosts = append(slices.Clone(hosts[:3]), hosts[6])
		peer.Orchestration.ServiceSecrets, peer.Access.Dashboard.OIDC, peer.AuxiliaryImages = nil, nil, nil
		key := *index["Secret/ceph-stretch-cephadm-ssh-key"].Spec.(*SecretSpec)
		peer.Access.SSH.KeyPairRef = "peer-cephadm-ssh-key"
		peer.Orchestration.Services = []map[string]any{
			{"service_type": "mon", "placement": map[string]any{"label": "osd"}},
			{"service_type": "mgr", "placement": map[string]any{"label": "osd"}},
			{"service_type": "rbd-mirror", "placement": map[string]any{"label": "osd"}},
		}
		for _, h := range peer.Topology.Hosts {
			disk := index["Machine/"+h.MachineRef].Spec.(*MachineSpec).Hardware.DataDisks[0]
			peer.Orchestration.Services = append(peer.Orchestration.Services, map[string]any{
				"service_type": "osd", "service_id": h.MachineRef,
				"placement": map[string]any{"hosts": []any{h.MachineRef}},
				"spec":      map[string]any{"data_devices": map[string]any{"paths": []any{"/dev/disk/by-id/wwn-" + disk.WWN}}},
			})
		}
		c.Orchestration.Services = slices.DeleteFunc(slices.Clone(c.Orchestration.Services), func(svc map[string]any) bool {
			placement, _ := svc["placement"].(map[string]any)
			hosts, _ := placement["hosts"].([]any)
			return len(hosts) == 1 && strings.Contains(hosts[0].(string), "-dc2-")
		})
		var drop []string
		mirror := &CephReplicationSpec{ClusterRef: "ceph-stretch", PeerClusterRef: "peer"}
		added := []Object{cephObject(Secret, "peer-cephadm-ssh-key", &key), cephObject(CephCluster, "peer", &peer), cephObject(CephReplication, "mirror", mirror)}
		for _, name := range []string{"root", "data"} {
			mirror.PoolPairs = append(mirror.PoolPairs, CephPoolPair{PoolRef: name, PeerPoolRef: name + "-copy", Mode: "pool"})
			added = append(added, cephObject(CephPool, name, &CephPoolSpec{ClusterRef: "ceph-stretch", Role: "rbd"}),
				cephObject(CephPool, name+"-copy", &CephPoolSpec{ClusterRef: "peer", Role: "rbd", NativeName: name}))
		}
		added = append(added, cephObject(CephRBDImage, "disk", &CephRBDImageSpec{ClusterRef: "ceph-stretch", PoolRef: "root", Features: []string{"journaling"}, SizeBytes: 4096}))
		mirror.PoolPairs[0].Mode = "image"
		mirror.PoolPairs[0].ImageRefs = []string{"disk"}
		return added, drop
	})
}
