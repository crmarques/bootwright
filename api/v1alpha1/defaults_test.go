package v1alpha1

import (
	"slices"
	"strings"
	"testing"
)

func TestEffectiveFieldDefaults(t *testing.T) {
	p := &CephPoolSpec{Replicated: &CephReplicated{Size: new(5)}}
	m := &MachineSpec{Hardware: &MachineHardware{DataDisks: []DataDisk{{OnInstall: "metadataClear"}}}}
	n := &NetworkSpec{MTU: new(9000)}
	v := &MachineProviderSpec{VSphere: &VSphereProvider{VCenters: []VCenter{{}, {Port: new(4433)}}}}
	a := &ArtifactServerSpec{}
	objects := []Object{{Kind: CephPool, Metadata: Metadata{Name: "pool"}, Spec: p}, {Kind: Machine, Spec: m}, {Kind: MachineProvider, Spec: v}, {Kind: Network, Spec: n}, {Kind: ArtifactServer, Spec: a}}
	for range 2 {
		if err := applyDefaults(objects); err != nil {
			t.Fatal(err)
		}
		if p.NativeName != "pool" || *p.Replicated.Size != 5 || *p.Replicated.MinSize != 2 || p.Erasure != nil || m.Hardware.DataDisks[0].OnInstall != "metadataClear" || m.Hardware.DataDisks[0].OnRemoval != "retain" || *n.MTU != 9000 || n.Libvirt != nil || *v.VSphere.VCenters[0].Port != 443 || *v.VSphere.VCenters[1].Port != 4433 || *a.Port != 8443 || a.TLS.MinVersion != "TLSv1.2" {
			t.Fatal("default selected a different arm or overrode explicit input")
		}
	}
}

func TestDerivedDefaults(t *testing.T) {
	env := &EnvironmentSpec{Domains: Domains{Base: "example.test", Clusters: "clusters.example.test"}}
	provider := &MachineProviderSpec{Baremetal: &BaremetalProvider{NetworkAttachments: []NetworkAttachment{{Name: "wire"}}, Defaults: &BaremetalDefaults{BMC: &BMCDefaults{CredentialsRef: "login", TLS: &BMCTrust{TrustBundleRef: "ca"}}}}}
	host := &BareMetalHostSpec{ProviderRef: "metal", NICs: []PhysicalNIC{{Name: "lan"}}}
	other := &BareMetalHostSpec{ProviderRef: "metal", BMC: MachineBMC{CredentialsRef: "override", TLS: &BMCTLS{Verification: "unverified"}}}
	m := &MachineSpec{Access: &MachineAccess{SSH: &MachineSSH{}}, Network: &MachineNetwork{Contacts: []MachineContact{{Name: "ssh", Address: "192.0.2.1"}}}}
	svc := &ManagedNTPServer{ManagedService: ManagedService{MachineRef: "machine", Endpoints: []ServiceEndpoint{{Name: "time", AddressRef: "ssh"}}}}
	cluster := &OpenShiftClusterSpec{Nodes: []OpenShiftNode{{Name: "one"}, {Name: "two", FQDN: "explicit.example.test"}}}
	cluster.Release.Version = "4.21.3"
	objects := []Object{
		{Kind: OpenShiftCluster, Metadata: Metadata{Name: "example"}, Spec: cluster},
		{Kind: BareMetalHost, Spec: host}, {Kind: BareMetalHost, Spec: other},
		{Kind: Environment, Spec: env}, {Kind: MachineProvider, Metadata: Metadata{Name: "metal"}, Spec: provider},
		{Kind: NTPServer, Spec: &NTPServerSpec{Managed: svc}}, {Kind: Machine, Metadata: Metadata{Name: "machine"}, Spec: m},
	}
	for range 2 {
		if err := applyDefaults(objects); err != nil {
			t.Fatal(err)
		}
		if host.BMC.CredentialsRef != "login" || host.BMC.TLS == nil || host.BMC.TLS.TrustBundleRef != "ca" || host.NICs[0].AttachmentRef != "wire" || other.BMC.CredentialsRef != "override" || other.BMC.TLS.TrustBundleRef != "" {
			t.Fatal("provider inheritance")
		}
		if cluster.Nodes[0].FQDN != "one.example.clusters.example.test" || cluster.Nodes[1].FQDN != "explicit.example.test" || cluster.Release.Channel != "stable-4.21" {
			t.Fatal("cluster defaults")
		}
		if m.Access.SSH.AddressRef != "ssh" || svc.BindAddress != "192.0.2.1" {
			t.Fatal("access defaults")
		}
	}
}

func TestStorageAndNetworkDefaults(t *testing.T) {
	network := &NetworkSpec{IPv6: &Subnet{CIDR: "2001:db8::/64", Gateway: "2001:db8::1"}, Libvirt: &LibvirtNetwork{}}
	fs := &CephFilesystemSpec{DefaultDataPoolRef: "primary", SubvolumeGroups: []CephSubvolumeGroup{{Name: "main"}, {Name: "archive", PoolLayoutRef: "cold", UID: new(7)}}}
	sub := &CephSubvolumeSpec{FilesystemRef: "files", GroupRef: "archive"}
	override := &CephSubvolumeSpec{FilesystemRef: "files", GroupRef: "archive", PoolLayoutRef: "primary", GID: new(9)}
	gateway := &CephObjectGatewaySpec{ClusterRef: "storage", Endpoint: &CephGatewayEndpoint{}}
	private := &CephObjectGatewaySpec{ClusterRef: "storage"}
	image := &CephRBDImageSpec{PoolRef: "meta", DataPoolRef: "separate"}
	objects := []Object{
		{Kind: Network, Spec: network},
		{Kind: CephSubvolume, Spec: sub}, {Kind: CephSubvolume, Spec: override},
		{Kind: CephFilesystem, Metadata: Metadata{Name: "files"}, Spec: fs},
		{Kind: CephObjectGateway, Metadata: Metadata{Name: "objects"}, Spec: gateway},
		{Kind: CephObjectGateway, Metadata: Metadata{Name: "private"}, Spec: private},
		{Kind: CephRBDImage, Spec: image},
		{Kind: Environment, Spec: &EnvironmentSpec{Domains: Domains{Base: "example.test"}}},
	}
	for range 2 {
		if err := applyDefaults(objects); err != nil {
			t.Fatal(err)
		}
		if network.Libvirt.HostAddress != "2001:db8::1" || len(network.SiteRefs) != 0 {
			t.Fatal("incorrect bridge address or restricted network scope")
		}
		if fs.SubvolumeGroups[0].PoolLayoutRef != "primary" || *fs.SubvolumeGroups[1].UID != 7 || sub.PoolLayoutRef != "cold" || *sub.UID != 0 || override.PoolLayoutRef != "primary" || *override.GID != 9 {
			t.Fatal("incorrect volume layout or owner")
		}
		if private.Endpoint != nil || gateway.Endpoint == nil || gateway.Endpoint.FQDN != "objects.storage.example.test" || image.DataPoolRef != "separate" {
			t.Fatal("incorrect gateway or image pool")
		}
	}
}

func TestAdmissionOrderRanksEveryInputKind(t *testing.T) {
	var input []Kind
	for _, k := range Kinds() {
		if k.Location() == Input {
			input = append(input, k)
		}
	}
	ranked := slices.Clone(admissionOrder)
	slices.Sort(input)
	slices.Sort(ranked)
	if !slices.Equal(input, ranked) {
		t.Fatalf("admission order %v differs from input kinds %v", ranked, input)
	}
}

func TestUnrankedKindIsRefused(t *testing.T) {
	objects := []Object{{Kind: Environment, Spec: &EnvironmentSpec{}}, {Kind: Kind("Unranked"), Spec: &EnvironmentSpec{}}}
	if err := applyDefaults(objects); err == nil || !strings.Contains(err.Error(), "no admission rank") {
		t.Fatalf("unranked kind was not refused: %v", err)
	}
}
