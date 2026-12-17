package blueprint

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestEffectiveFieldDefaults(t *testing.T) {
	p := &api.CephPoolSpec{Replicated: &api.CephReplicated{Size: new(5)}}
	m := &api.MachineSpec{Hardware: &api.MachineHardware{DataDisks: []api.DataDisk{{OnInstall: "metadataClear"}}}}
	n := &api.NetworkSpec{MTU: new(9000)}
	v := &api.MachineProviderSpec{VSphere: &api.VSphereProvider{VCenters: []api.VCenter{{}, {Port: new(4433)}}}}
	a := &api.ArtifactServerSpec{}
	objects := []api.Object{{Kind: api.CephPool, Metadata: api.Metadata{Name: "pool"}, Spec: p}, {Kind: api.Machine, Spec: m}, {Kind: api.MachineProvider, Spec: v}, {Kind: api.Network, Spec: n}, {Kind: api.ArtifactServer, Spec: a}}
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
	env := &api.EnvironmentSpec{Domains: api.Domains{Base: "example.test", Clusters: "clusters.example.test"}}
	provider := &api.MachineProviderSpec{Baremetal: &api.BaremetalProvider{NetworkAttachments: []api.NetworkAttachment{{Name: "wire"}}, Defaults: &api.BaremetalDefaults{BMC: &api.BMCDefaults{CredentialsRef: "login", TLS: &api.BMCTrust{TrustBundleRef: "ca"}}}}}
	host := &api.BareMetalHostSpec{ProviderRef: "metal", NICs: []api.PhysicalNIC{{Name: "lan"}}}
	other := &api.BareMetalHostSpec{ProviderRef: "metal", BMC: api.MachineBMC{CredentialsRef: "override", TLS: &api.BMCTLS{Verification: "unverified"}}}
	m := &api.MachineSpec{Access: &api.MachineAccess{SSH: &api.MachineSSH{}}, Network: &api.MachineNetwork{Contacts: []api.MachineContact{{Name: "ssh", Address: "192.0.2.1"}}}}
	svc := &api.ManagedNTPServer{ManagedService: api.ManagedService{MachineRef: "machine", Endpoints: []api.ServiceEndpoint{{Name: "time", AddressRef: "ssh"}}}}
	cluster := &api.OpenShiftClusterSpec{Nodes: []api.OpenShiftNode{{Name: "one"}, {Name: "two", FQDN: "explicit.example.test"}}}
	cluster.Release.Version = "4.21.3"
	objects := []api.Object{
		{Kind: api.OpenShiftCluster, Metadata: api.Metadata{Name: "example"}, Spec: cluster},
		{Kind: api.BareMetalHost, Spec: host}, {Kind: api.BareMetalHost, Spec: other},
		{Kind: api.Environment, Spec: env}, {Kind: api.MachineProvider, Metadata: api.Metadata{Name: "metal"}, Spec: provider},
		{Kind: api.NTPServer, Spec: &api.NTPServerSpec{Managed: svc}}, {Kind: api.Machine, Metadata: api.Metadata{Name: "machine"}, Spec: m},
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
	network := &api.NetworkSpec{IPv6: &api.Subnet{CIDR: "2001:db8::/64", Gateway: "2001:db8::1"}, Libvirt: &api.LibvirtNetwork{}}
	fs := &api.CephFilesystemSpec{DefaultDataPoolRef: "primary", SubvolumeGroups: []api.CephSubvolumeGroup{{Name: "main"}, {Name: "archive", PoolLayoutRef: "cold", UID: new(7)}}}
	sub := &api.CephSubvolumeSpec{FilesystemRef: "files", GroupRef: "archive"}
	override := &api.CephSubvolumeSpec{FilesystemRef: "files", GroupRef: "archive", PoolLayoutRef: "primary", GID: new(9)}
	gateway := &api.CephObjectGatewaySpec{ClusterRef: "storage", Endpoint: &api.CephGatewayEndpoint{}}
	private := &api.CephObjectGatewaySpec{ClusterRef: "storage"}
	image := &api.CephRBDImageSpec{PoolRef: "meta", DataPoolRef: "separate"}
	objects := []api.Object{
		{Kind: api.Network, Spec: network},
		{Kind: api.CephSubvolume, Spec: sub}, {Kind: api.CephSubvolume, Spec: override},
		{Kind: api.CephFilesystem, Metadata: api.Metadata{Name: "files"}, Spec: fs},
		{Kind: api.CephObjectGateway, Metadata: api.Metadata{Name: "objects"}, Spec: gateway},
		{Kind: api.CephObjectGateway, Metadata: api.Metadata{Name: "private"}, Spec: private},
		{Kind: api.CephRBDImage, Spec: image},
		{Kind: api.Environment, Spec: &api.EnvironmentSpec{Domains: api.Domains{Base: "example.test"}}},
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
	var input []api.Kind
	for _, k := range api.Kinds() {
		if k.Location() == api.Input {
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
	objects := []api.Object{{Kind: api.Environment, Spec: &api.EnvironmentSpec{}}, {Kind: api.Kind("Unranked"), Spec: &api.EnvironmentSpec{}}}
	if err := applyDefaults(objects); err == nil || !strings.Contains(err.Error(), "no admission rank") {
		t.Fatalf("unranked kind was not refused: %v", err)
	}
}
