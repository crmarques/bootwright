package v1alpha1

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func cephObject(kind Kind, name string, spec any) Object {
	return Object{APIVersion: APIVersion, Kind: kind, Metadata: Metadata{Name: name}, Spec: spec}
}

func secretSpecOf(docs []Object, name string) *SecretSpec {
	s, _ := lookup[SecretSpec](objectIndex(docs), Secret, name)
	return s
}

func cephExample(t *testing.T) ([]Object, *CephClusterSpec) {
	t.Helper()
	docs, _ := exampleDocuments(t)
	c, ok := lookup[CephClusterSpec](objectIndex(docs), CephCluster, "ceph-stretch")
	if !ok {
		t.Fatal("missing Ceph example")
	}
	if err := ValidateCeph(docs); err != nil {
		t.Fatal(err)
	}
	return docs, c
}

func TestCephPreflightPackageVersion(t *testing.T) {
	_, c := cephExample(t)
	for _, version := range []string{"", "latest", "5.0.3", "5.0.3-1*"} {
		c.Orchestration.PreflightPackageVersion = version
		if c.validate() == nil {
			t.Errorf("accepted unpinned preflight package %q", version)
		}
	}
}

func TestCephGatewayBindings(t *testing.T) {
	docs, c := cephExample(t)
	c.Orchestration.Services = append(c.Orchestration.Services, map[string]any{"service_type": "rgw", "service_id": "other", "placement": map[string]any{"label": "osd"}})
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted unbound RGW service")
	}
	gw := &CephObjectGatewaySpec{ClusterRef: "ceph-stretch", ServiceRef: "rgw.other", Realm: "other", ZoneGroup: "other", Zone: "other"}
	docs = append(docs, cephObject(CephObjectGateway, "other", gw))
	slices.Reverse(c.Orchestration.Services)
	slices.Reverse(docs)
	if err := ValidateCeph(docs); err != nil {
		t.Fatal(err)
	}
	gw.ServiceRef = "rgw.default"
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted two gateways for one service")
	}
	gw.ServiceRef = "rgw.other"
	gw.Zone = "default"
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted duplicate zone")
	}
	gw.Zone = "other"
	user := &CephObjectUserSpec{ClusterRef: gw.ClusterRef, ObjectGatewayRef: "rgw-default", AccessKeyRef: "object-key"}
	bucket := &CephObjectBucketSpec{ClusterRef: gw.ClusterRef, ObjectGatewayRef: "rgw-default", OwnerRef: "owner"}
	docs = append(docs, cephObject(Secret, "object-key", &SecretSpec{Type: "usernamePassword"}),
		cephObject(CephObjectUser, "owner", user), cephObject(CephObjectBucket, "bucket", bucket))
	if err := ValidateCeph(docs); err != nil {
		t.Fatal(err)
	}
	docs[len(docs)-1].Metadata.Name = "ab"
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted short bucket name")
	}
	docs[len(docs)-1].Metadata.Name = "bucket"
	user.ObjectGatewayRef = "other"
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted bucket owner from another gateway")
	}
	user.ObjectGatewayRef = "rgw-default"
	c.Orchestration.ServiceSecrets = nil
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted authenticated gateway without bound TLS")
	}
}

func TestCephStandaloneChecks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*CephClusterSpec)
	}{
		{"monitor on undeclared host", func(c *CephClusterSpec) { c.Topology.Hosts[1].MachineRef = "absent" }},
		{"unresolved site", func(c *CephClusterSpec) { c.Topology.Stretch.DataSiteRefs[0] = "missing" }},
		{"tiebreaker receives extra services", func(c *CephClusterSpec) {
			c.Topology.Hosts[len(c.Topology.Hosts)-1].Labels = append(c.Topology.Hosts[len(c.Topology.Hosts)-1].Labels, "monitoring")
		}},
		{"wrong Secret type", func(c *CephClusterSpec) {
			c.Orchestration.ServiceSecrets[0].SecretRef = c.Access.Dashboard.AdminRef
			c.Orchestration.ServiceSecrets[1].SecretRef = c.Access.Dashboard.AdminRef
		}},
		{"OSD paths outside declared disks", func(c *CephClusterSpec) {
			for _, s := range c.Orchestration.Services {
				if s["service_type"] == "osd" {
					s["spec"] = map[string]any{"data_devices": map[string]any{"paths": []any{"/dev/sda"}}}
					return
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, c := cephExample(t)
			tc.mutate(c)
			if err := ValidateCeph(docs); err == nil {
				t.Fatal("accepted invalid inventory")
			}
		})
	}
}

func TestCephFilesystemAttachments(t *testing.T) {
	docs, _ := cephExample(t)
	fs, _ := lookup[CephFilesystemSpec](objectIndex(docs), CephFilesystem, "cephfs")
	sub := &CephSubvolumeSpec{ClusterRef: fs.ClusterRef, FilesystemRef: "cephfs", GroupRef: "csi"}
	docs = append(docs, cephObject(CephSubvolume, "vol", sub))
	for _, pool := range []string{"archive", "fast"} {
		docs = append(docs, cephObject(CephPool, pool, &CephPoolSpec{ClusterRef: fs.ClusterRef, Role: "cephfsData"}))
		fs.AdditionalDataPoolRefs = append(fs.AdditionalDataPoolRefs, pool)
		if err := ValidateCeph(docs); err != nil {
			t.Fatal(err)
		}
	}
	slices.Reverse(fs.AdditionalDataPoolRefs)
	sub.PoolLayoutRef = "archive"
	if err := ValidateCeph(docs); err != nil {
		t.Fatal(err)
	}
	fs.AdditionalDataPoolRefs = fs.AdditionalDataPoolRefs[:1]
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted an unattached layout")
	}
	sub.PoolLayoutRef = ""
	sub.GroupRef = "missing"
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted an undeclared group")
	}
	sub.GroupRef = "csi"
	fs.DefaultDataPoolRef = fs.MetadataPoolRef
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted a metadata pool as default data")
	}
}

func TestCephSMBIdentity(t *testing.T) {
	docs, c := cephExample(t)
	c.Topology.Stretch = nil
	c.AuxiliaryImages["samba"], c.AuxiliaryImages["samba_metrics"] = "samba:v1", "samba-metrics:v1"
	smb := &CephSMBResourceSpec{ClusterRef: "ceph-stretch", Native: map[string]any{"resource_type": "ceph.smb.cluster", "cluster_id": "users"}}
	share := &CephSMBResourceSpec{ClusterRef: smb.ClusterRef, SMBClusterRef: "users", FilesystemRef: "cephfs", Native: map[string]any{"resource_type": "ceph.smb.share", "cluster_id": "users", "share_id": "home", "cephfs": map[string]any{"volume": "cephfs"}}}
	docs = append(docs, cephObject(CephSMBResource, "users", smb), cephObject(CephSMBResource, "home", share))
	if err := ValidateCeph(docs); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCeph(append(docs, cephObject(CephSMBResource, "alias", share))); err == nil {
		t.Fatal("accepted repeated SMB native key")
	}
	c.Orchestration.Services = append(c.Orchestration.Services, map[string]any{"service_type": "nfs", "service_id": "homes"})
	export := &CephNFSExportSpec{ClusterRef: smb.ClusterRef, ServiceRef: "nfs.homes", FilesystemRef: "cephfs", Native: map[string]any{"pseudo": "/homes", "path": "/homes", "protocols": []any{4}, "transports": []any{"TCP"}}}
	if err := ValidateCeph(append(docs, cephObject(CephNFSExport, "homes", export))); err == nil {
		t.Fatal("accepted mixed SMB and NFS backing")
	}
	share.Native["cluster_id"] = "other"
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted conflicting cluster identities")
	}
}

func TestCephReplicationPairs(t *testing.T) {
	docs, c := cephExample(t)
	// Split the six storage hosts into two separate clusters.
	c.Topology.Stretch = nil
	peer := *c
	peer.Topology.Hosts = c.Topology.Hosts[3:6]
	peer.Topology.BootstrapMachineRef = peer.Topology.Hosts[0].MachineRef
	c.Topology.Hosts = c.Topology.Hosts[:3]
	c.Orchestration.Services = nil
	peer.Orchestration.Services = nil
	peer.Orchestration.ServiceSecrets = nil
	peer.Access.Dashboard.OIDC = nil
	key := *secretSpecOf(docs, "ceph-stretch-cephadm-ssh-key")
	peer.Access.SSH.KeyPairRef = "peer-cephadm-ssh-key"
	docs = append(docs, cephObject(Secret, "peer-cephadm-ssh-key", &key))
	index := objectIndex(docs)
	for _, cluster := range []*CephClusterSpec{c, &peer} {
		every := map[string]any{"hosts": []any{cluster.Topology.Hosts[0].MachineRef, cluster.Topology.Hosts[1].MachineRef, cluster.Topology.Hosts[2].MachineRef}}
		cluster.Orchestration.Services = []map[string]any{
			{"service_type": "mon", "placement": every}, {"service_type": "mgr", "placement": every},
		}
		for _, h := range cluster.Topology.Hosts {
			machine, _ := lookup[MachineSpec](index, Machine, h.MachineRef)
			disk := machine.Hardware.DataDisks[0]
			cluster.Orchestration.Services = append(cluster.Orchestration.Services, map[string]any{
				"service_type": "osd", "service_id": h.MachineRef,
				"placement": map[string]any{"hosts": []any{h.MachineRef}},
				"spec":      map[string]any{"data_devices": map[string]any{"paths": []any{"/dev/disk/by-id/wwn-" + disk.WWN}}},
			})
		}
	}
	c.Orchestration.Services = append(c.Orchestration.Services, map[string]any{"service_type": "mds", "service_id": "cephfs", "placement": map[string]any{"label": "osd"}})
	c.Orchestration.ServiceSecrets = nil
	c.Access.Dashboard.OIDC = nil
	c.AuxiliaryImages, peer.AuxiliaryImages = nil, nil
	docs = slices.DeleteFunc(docs, func(o Object) bool {
		return o.Kind == CephObjectGateway || o.Kind == CephObjectUser || o.Kind == CephObjectBucket
	})
	peer.Orchestration.Services = append(peer.Orchestration.Services, map[string]any{"service_type": "rbd-mirror", "placement": map[string]any{"label": "osd"}})
	mirror := &CephReplicationSpec{ClusterRef: "ceph-stretch", PeerClusterRef: "peer"}
	docs = append(docs, cephObject(CephCluster, "peer", &peer), cephObject(CephReplication, "mirror", mirror))
	for _, name := range []string{"root", "data"} {
		mirror.PoolPairs = append(mirror.PoolPairs, CephPoolPair{PoolRef: name, PeerPoolRef: name + "-copy", Mode: "pool"})
		docs = append(docs, cephObject(CephPool, name, &CephPoolSpec{ClusterRef: mirror.ClusterRef, Role: "rbd"}),
			cephObject(CephPool, name+"-copy", &CephPoolSpec{ClusterRef: mirror.PeerClusterRef, Role: "rbd", NativeName: name}))
	}
	image := &CephRBDImageSpec{ClusterRef: mirror.ClusterRef, PoolRef: "root", Features: []string{"journaling"}, SizeBytes: 4096}
	docs = append(docs, cephObject(CephRBDImage, "disk", image))
	mirror.PoolPairs[0].Mode = "image"
	mirror.PoolPairs[0].ImageRefs = []string{"disk"}
	slices.Reverse(mirror.PoolPairs)
	if err := ValidateCeph(docs); err != nil {
		t.Fatal(err)
	}
	ApplyDerivedDefaults(docs)
	if image.DataPoolRef != "root" || ValidateCeph(docs) != nil {
		t.Fatal("resolved primary pool prevented image replication")
	}
	image.DataPoolRef = "data"
	if ValidateCeph(docs) == nil {
		t.Fatal("accepted image replication with separate data pool")
	}
	image.DataPoolRef = "root"
	image.Features = nil
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted unjournaled image")
	}
	image.Features = []string{"journaling"}
	client := &CephClientSpec{ClusterRef: mirror.PeerClusterRef, PoolRef: "root", Access: "readOnly"}
	if err := ValidateCeph(append(docs, cephObject(CephClient, "access", client))); err == nil {
		t.Fatal("accepted cross-cluster client scope")
	}
	mirror.PoolPairs[1].PeerPoolRef = "data-copy"
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted mismatched native pool names")
	}
}

func TestCephNetworkReservations(t *testing.T) {
	docs, c := cephExample(t)
	if err := ValidateInfrastructure(docs); err != nil {
		t.Fatal(err)
	}
	var ingress map[string]any
	for _, svc := range c.Orchestration.Services {
		if svc["service_type"] == "ingress" && svc["service_id"] == "rgw.default" {
			ingress = nativeMap(svc["spec"])
		}
	}
	if ingress == nil {
		t.Fatal("missing gateway ingress")
	}
	ingress["first_virtual_router_id"] = 51
	if err := ValidateInfrastructure(docs); err == nil {
		t.Fatal("accepted duplicate virtual router ID")
	}
	ingress["first_virtual_router_id"] = 52
	ingress["virtual_ip"] = "198.51.100.11/24"
	if err := ValidateInfrastructure(docs); err == nil {
		t.Fatal("accepted IP address assigned to a Machine")
	}
}

func TestCephSSHKeyRoles(t *testing.T) {
	docs, c := cephExample(t)
	index := objectIndex(docs)
	env, _ := lookup[EnvironmentSpec](index, Environment, "cloud-platform")
	original := c.Access.SSH.KeyPairRef
	c.Access.SSH.KeyPairRef = env.RemoteMachinesAccessKey.KeyPairRef
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted lifecycle key on Ceph")
	}
	c.Access.SSH.KeyPairRef = original
	ocp, _ := lookup[OpenShiftClusterSpec](index, OpenShiftCluster, "hub-east")
	arbiter, _ := lookup[MachineSpec](index, Machine, "ceph-dc3-arbiter")
	ocp.Install.NodeSSH.KeyPairRef = arbiter.Access.SSH.KeyPairRef
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted a provided Machine key on OpenShift")
	}
}

// Proves: CEPH-8
func TestCephFIPSRefusesEd25519ClusterKey(t *testing.T) {
	ed, ecdsa := "ed25519", "ecdsaP256"
	for _, tc := range []struct {
		name    string
		keyType *string
		fips    bool
		refused bool
	}{
		{"generated default", nil, true, true},
		{"explicit ed25519", &ed, true, true},
		{"ecdsa", &ecdsa, true, false},
		{"outside FIPS mode", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, c := cephExample(t)
			if c.Security.FIPS == nil || !*c.Security.FIPS {
				t.Fatal("the example Ceph cluster no longer runs in FIPS mode")
			}
			*c.Security.FIPS = tc.fips
			secretSpecOf(docs, c.Access.SSH.KeyPairRef).Generate.KeyType = tc.keyType
			err := ValidateCeph(docs)
			if refused := err != nil && strings.Contains(err.Error(), "spec.access.ssh.keyPairRef requires a FIPS-compatible key"); refused != tc.refused || !tc.refused && err != nil {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestSMBDependencies(t *testing.T) {
	spec := &CephSMBResourceSpec{ClusterRef: "one", Native: map[string]any{"resource_type": "ceph.smb.cluster", "domain_settings": map[string]any{"join_sources": []any{map[string]any{"ref": "account"}}}}}
	join := func(cluster, name string) Object {
		return cephObject(CephSMBResource, name, &CephSMBResourceSpec{ClusterRef: cluster, Native: map[string]any{"resource_type": "ceph.smb.join.auth", "auth_id": "account"}})
	}
	index := map[string]Object{"CephSMBResource/other": join("two", "other")}
	if _, err := spec.sources(index); err == nil {
		t.Fatal("matched authorization from another cluster")
	}
	index["CephSMBResource/domain"] = join("one", "domain")
	g := infrastructure{index: index}
	deps := g.prerequisites(cephObject(CephSMBResource, "files", spec))
	if len(deps) != 1 || deps[0] != "CephSMBResource/domain" {
		t.Fatal(deps)
	}
}

func TestCephInstallAddressInPublicNetwork(t *testing.T) {
	// Proves: CEPH-5
	docs, _ := cephExample(t)
	m, ok := lookup[MachineSpec](objectIndex(docs), Machine, "ceph-dc1-02")
	if !ok || m.Network.InstallAddressRef != "ssh" {
		t.Fatal("unexpected example host")
	}
	m.Network.InstallAddressRef = "cluster"
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted an install address outside the public networks")
	}
	m.Network.InstallAddressRef = "ssh"
	if err := ValidateCeph(docs); err != nil {
		t.Fatal(err)
	}
}

func TestCephHostNeedsAPlatformPackageSource(t *testing.T) {
	// Proves: CEPH-93
	docs, _ := cephExample(t)
	index := objectIndex(docs)
	profile, ok := lookup[MachineInstallProfileSpec](index, MachineInstallProfile, "rhel-ceph-node")
	if !ok || profile.Subscription == nil {
		t.Fatal("unexpected example profile")
	}
	saved, repositories := *profile, profile.Customizations.Repositories
	profile.Subscription = nil
	if err := ValidateCeph(docs); err == nil || !strings.Contains(err.Error(), "platform package source") {
		t.Fatal("accepted an installed Ceph host with no platform package source", err)
	}
	entry := func(id, path string) OSRepository {
		return OSRepository{ID: id, BaseURL: "https://mirror.example.test/rhel9" + path}
	}
	profile.Customizations.Repositories = &OSRepositories{Configure: []OSRepository{entry("baseos", "/BaseOS")}}
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted a profile with no AppStream repository")
	}
	profile.Customizations.Repositories.Configure = []OSRepository{entry("baseos", "/BaseOS"), entry("appstream", "/AppStream")}
	if err := ValidateCeph(docs); err != nil {
		t.Fatal(err)
	}
	profile.Customizations.Repositories.Configure = []OSRepository{entry("baseos", "/baseos/os"), entry("appstream", "/appstream/os"), entry("extra", "/BaseOS")}
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted two BaseOS repositories")
	}
	*profile, profile.Customizations.Repositories = saved, repositories
	if err := ValidateCeph(docs); err != nil {
		t.Fatal(err)
	}
}

func TestConfiguredPlatformRepositories(t *testing.T) {
	// Proves: CEPH-93
	profileWith := func(urls ...string) *MachineInstallProfileSpec {
		var configure []OSRepository
		for i, u := range urls {
			configure = append(configure, OSRepository{ID: "r" + string(rune('a'+i)), BaseURL: u})
		}
		return &MachineInstallProfileSpec{Customizations: &OSCustomizations{Repositories: &OSRepositories{Configure: configure}}}
	}
	got, ok := profileWith("https://mirror.example.test/9/BaseOS/", "https://mirror.example.test/9/AppStream").ConfiguredPlatformRepositories()
	if !ok || got.BaseOS != "https://mirror.example.test/9/BaseOS" || got.AppStream != "https://mirror.example.test/9/AppStream" {
		t.Fatal(got, ok)
	}
	got, ok = profileWith("https://cdn.example.test/dist/9.6/x86_64/baseos/os", "https://cdn.example.test/dist/9.6/x86_64/appstream/os").ConfiguredPlatformRepositories()
	if !ok || got.BaseOS == "" || got.AppStream == "" {
		t.Fatal(got, ok)
	}
	for _, urls := range [][]string{
		{"https://mirror.example.test/9/BaseOS"},
		{"http://mirror.example.test/9/BaseOS", "http://mirror.example.test/9/AppStream"},
		{"https://mirror.example.test/9/BaseOS", "https://mirror.example.test/9/AppStream", "https://other.example.test/BaseOS"},
		{"https://mirror.example.test/9/other", "https://mirror.example.test/9/AppStream"},
	} {
		if _, ok := profileWith(urls...).ConfiguredPlatformRepositories(); ok {
			t.Fatal("selected", urls)
		}
	}
	if _, ok := (&MachineInstallProfileSpec{}).ConfiguredPlatformRepositories(); ok {
		t.Fatal("selected from an empty profile")
	}
}

func TestCephListenerSources(t *testing.T) {
	// Proves: CEPH-100
	docs, c := cephExample(t)
	c.Access.AllowedSources = []string{"192.0.2.64/26", "2001:db8::/48", "ceph-dc1-02"}
	if err := ValidateCeph(docs); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{{"0.0.0.0/0"}, {"::/0"}, {"192.0.2.65/26"}, {"192.0.2.1"}, {"no-such-machine"}, {"192.0.2.64/26", "192.0.2.64/26"}} {
		c.Access.AllowedSources = bad
		if err := ValidateCeph(docs); err == nil {
			t.Errorf("accepted listener sources %q", bad)
		}
	}
	c.Access.AllowedSources = []string{"192.0.2.64/26"}
	profile, ok := lookup[MachineInstallProfileSpec](objectIndex(docs), MachineInstallProfile, "rhel-ceph-node")
	if !ok || !profile.enablesFirewall() {
		t.Fatal("unexpected example profile")
	}
	enabled := false
	profile.Customizations.Security.Firewall.Enabled = &enabled
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted listener sources on a listener host whose profile does not enable the firewall")
	}
	c.Access.AllowedSources = nil
	if err := ValidateCeph(docs); err != nil {
		t.Fatal("a cluster without listener sources must not need the firewall", err)
	}
}

func TestCephBootstrapIsInstalled(t *testing.T) {
	// Proves: CEPH-4
	docs, c := cephExample(t)
	c.Topology.BootstrapMachineRef = "ceph-dc3-arbiter"
	cephService := c.Orchestration.Services[0]
	if cephService["service_type"] != "mon" || cephService["placement"].(map[string]any)["label"] != "mon" {
		t.Fatal("unexpected example service")
	}
	if err := ValidateCeph(docs); err == nil {
		t.Fatal("accepted a provided bootstrap host")
	}
}

// Proves: SECRETS-9
func TestKeyRolePairs(t *testing.T) {
	use := func(object string, role KeyRole, ref string) KeyUse {
		return KeyUse{Role: role, Object: object, Ref: ref}
	}
	env := use("Environment/e", EnvironmentAccessRole, "k")
	machine := use("Machine/m1", MachineAccessRole, "k")
	otherMachine := use("Machine/m2", MachineAccessRole, "k")
	node := use("OpenShiftCluster/o1", NodeLoginRole, "k")
	otherNode := use("OpenShiftCluster/o2", NodeLoginRole, "k")
	ceph := use("CephCluster/c1", ClusterSSHRole, "k")
	otherCeph := use("CephCluster/c2", ClusterSSHRole, "k")
	for _, tc := range []struct {
		name        string
		first, next KeyUse
		separated   bool
	}{
		{"environment and machine", env, machine, true},
		{"machine and machine", machine, otherMachine, false},
		{"environment and node login", env, node, true},
		{"machine and node login", machine, node, true},
		{"environment and ceph", env, ceph, true},
		{"machine and ceph", machine, ceph, true},
		{"node login and ceph", node, ceph, true},
		{"node login and node login", node, otherNode, true},
		{"ceph and ceph", ceph, otherCeph, true},
		{"one object", env, use("Environment/e", EnvironmentAccessRole, "k"), false},
	} {
		if got := tc.first.Separated(tc.next); got != tc.separated || tc.next.Separated(tc.first) != tc.separated {
			t.Errorf("%s: separated = %v, want %v", tc.name, got, tc.separated)
		}
	}
}

// Proves: SECRETS-9
func TestKeyRoleNamesMustDiffer(t *testing.T) {
	docs, _ := cephExample(t)
	index := objectIndex(docs)
	env, _ := lookup[EnvironmentSpec](index, Environment, "cloud-platform")
	arbiter, _ := lookup[MachineSpec](index, Machine, "ceph-dc3-arbiter")
	arbiter.Access.SSH.KeyPairRef = env.RemoteMachinesAccessKey.KeyPairRef
	err := ValidateCeph(docs)
	var problem *ObjectProblem
	if !errors.As(err, &problem) || problem.Code != "secrets.invalid" || problem.Identity != "Machine/ceph-dc3-arbiter" {
		t.Fatalf("Environment key as a Machine key: %v", err)
	}
	if !strings.Contains(err.Error(), string(EnvironmentAccessRole)) || !strings.Contains(err.Error(), "Environment/cloud-platform") {
		t.Fatalf("the message does not name both roles: %v", err)
	}
}

// cephOnGuests moves every installed Ceph host of the example onto one
// provider and selects the OSDs by paths.
func cephOnGuests(t *testing.T, provider *MachineProviderSpec, paths ...any) []Object {
	t.Helper()
	docs, c := cephExample(t)
	index := objectIndex(docs)
	for _, h := range c.Topology.Hosts {
		if m, _ := lookup[MachineSpec](index, Machine, h.MachineRef); m.OS.Install != nil {
			m.Hardware = &MachineHardware{ProviderRef: "guests", ProfileRef: "ceph"}
		}
	}
	for _, s := range c.Orchestration.Services {
		if s["service_type"] == "osd" {
			s["spec"] = map[string]any{"data_devices": map[string]any{"paths": paths}}
		}
	}
	return append(docs, cephObject(MachineProvider, "guests", provider))
}

func cephProfiles() []MachineProfile {
	return []MachineProfile{{Name: "ceph", CPU: 4, MemoryMiB: 8192, DiskGiB: 40, DataDisks: []ProfileDisk{
		{Name: "osd-1", SizeGiB: 30, Media: "ssd"}, {Name: "scratch", SizeGiB: 5}, {Name: "osd-2", SizeGiB: 30, Media: "hdd"},
	}}}
}

// Proves: CEPH-105, CEPH-S33
func TestCephHostsOnVirtualMachines(t *testing.T) {
	libvirt := &MachineProviderSpec{Libvirt: &LibvirtProvider{MachineRef: "controller", MachineProfiles: cephProfiles()}}
	if err := ValidateCeph(cephOnGuests(t, libvirt, "/dev/sdb", "/dev/sdc")); err != nil {
		t.Fatal("refused OSDs on the media disks of libvirt guests:", err)
	}
	for _, tc := range []struct {
		name     string
		provider *MachineProviderSpec
		paths    []any
		want     string
	}{
		{"the root disk", libvirt, []any{"/dev/sda"}, `osd path "/dev/sda" names no data disk with media of profile ceph`},
		{"past the media disks", libvirt, []any{"/dev/sdd"}, `osd path "/dev/sdd" names no data disk with media`},
		{"a virtio disk", libvirt, []any{"/dev/vdb"}, `osd path "/dev/vdb" names no data disk with media`},
		{"a bare-metal selector", libvirt, []any{"/dev/disk/by-serial/osd-1"}, "names no data disk with media"},
		{"one disk twice", libvirt, []any{"/dev/sdb", "/dev/sdb"}, "selects disk /dev/sdb of Ceph host"},
		{"vSphere", &MachineProviderSpec{VSphere: &VSphereProvider{MachineProfiles: cephProfiles()}}, []any{"/dev/sdb"}, "on vsphere provider guests, which gives a data disk no identity"},
		{"KubeVirt", &MachineProviderSpec{KubeVirt: &KubeVirtProvider{MachineProfiles: cephProfiles()}}, []any{"/dev/sdb"}, "of KubeVirt provider guests"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateCeph(cephOnGuests(t, tc.provider, tc.paths...))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want a refusal naming %q, got %v", tc.want, err)
			}
		})
	}
	docs := cephOnGuests(t, libvirt, "/dev/sdb")
	index := objectIndex(docs)
	index["Machine/ceph-dc1-01"].Spec.(*MachineSpec).Hardware.ProfileRef = "absent"
	if err := ValidateCeph(docs); err == nil || !strings.Contains(err.Error(), "with profile absent") {
		t.Fatal("accepted a guest whose profile is not declared", err)
	}
	unequal := cephOnGuests(t, libvirt, "/dev/sdb")
	small := cephProfiles()
	small[0].Name, small[0].DataDisks[0].SizeGiB = "small", 20
	unequal[len(unequal)-1].Spec.(*MachineProviderSpec).Libvirt.MachineProfiles = append(cephProfiles(), small[0])
	objectIndex(unequal)["Machine/ceph-dc1-01"].Spec.(*MachineSpec).Hardware.ProfileRef = "small"
	if err := ValidateCeph(unequal); err == nil || !strings.Contains(err.Error(), "equal, declared OSD data disk capacity") {
		t.Fatal("a stretch cluster did not count guest disk capacity", err)
	}
}
