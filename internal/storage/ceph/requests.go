package ceph

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
	"github.com/crmarques/bootwright/internal/substrate"
)

const Version = "ceph-core-v1"
const Implementation = "storage-ceph-core-v1"

const (
	CoreFamily        = "storage-core"
	ImageFamily       = "storage-image"
	HostFamily        = "storage-host"
	ConsumerFamily    = cephcluster.ConsumerFamily
	SMBFamily         = "storage-smb"
	SignOnFamily      = "storage-signon"
	ReplicationFamily = "storage-replication"
)

type Device struct {
	Path       string `json:"path"`
	Rotational bool   `json:"rotational,omitempty"`
	Serial     string `json:"serial"`
	SizeBytes  int64  `json:"sizeBytes"`
	WWN        string `json:"wwn,omitempty"`
}

type PhysicalIdentity struct {
	MACs    []string `json:"macs"`
	UUID    string   `json:"uuid"`
	RootWWN string   `json:"-"`
}

type Host struct {
	Address         string            `json:"address"`
	Devices         []Device          `json:"devices"`
	FIPSSubpolicies []string          `json:"fipsSubpolicies,omitempty"`
	Hardware        *PhysicalIdentity `json:"hardware,omitempty"`
	HostKeyRef      string            `json:"hostKeyRef,omitempty"`
	KnownHosts      string            `json:"knownHosts,omitempty"`
	KnownHostsRef   string            `json:"knownHostsRef,omitempty"`
	Labels          []string          `json:"labels"`
	Location        map[string]string `json:"location"`
	Machine         string            `json:"machine"`
	Name            string            `json:"name"`
	Physical        bool              `json:"physical,omitempty"`
	Port            int               `json:"port"`
	Provided        bool              `json:"provided,omitempty"`
	RetainRoot      bool              `json:"retainRoot,omitempty"`
	RootSerial      string            `json:"rootSerial,omitempty"`
	RootWWN         string            `json:"rootWWN,omitempty"`
	SSHKeyRef       string            `json:"sshKeyRef"`
	User            string            `json:"user"`
}

type Tool struct {
	PackageVersion string `json:"packageVersion"`
	Path           string `json:"path"`
}

type Policy struct {
	DeviceClass   string `json:"deviceClass"`
	FailureDomain string `json:"failureDomain"`
	Name          string `json:"name"`
	Root          string `json:"root"`
	Rule          string `json:"rule"`
	Size          int    `json:"size"`
}

type PoolAutoscale struct {
	Bulk        bool   `json:"bulk"`
	MaxPGs      int    `json:"maxPGs"`
	MinPGs      int    `json:"minPGs"`
	Mode        string `json:"mode"`
	TargetBytes int64  `json:"targetBytes"`
	TargetRatio string `json:"targetRatio"`
}

type PoolCompression struct {
	Algorithm     string `json:"algorithm"`
	MaxBlob       int64  `json:"maxBlob"`
	MinBlob       int64  `json:"minBlob"`
	Mode          string `json:"mode"`
	RequiredRatio string `json:"requiredRatio"`
}

type PoolErasure struct {
	CodingChunks    int               `json:"codingChunks"`
	DataChunks      int               `json:"dataChunks"`
	DeviceClass     string            `json:"deviceClass"`
	FailureDomain   string            `json:"failureDomain"`
	Plugin          string            `json:"plugin"`
	Profile         string            `json:"profile"`
	ProfileDefaults map[string]string `json:"profileDefaults"`
	Root            string            `json:"root"`
	StripeUnit      int               `json:"stripeUnit"`
	Technique       string            `json:"technique"`
}

type PoolQuota struct {
	MaxBytes   int64 `json:"maxBytes"`
	MaxObjects int64 `json:"maxObjects"`
}

type Pool struct {
	Application string          `json:"application"`
	Autoscale   PoolAutoscale   `json:"autoscale"`
	Compression PoolCompression `json:"compression"`
	CrushRule   string          `json:"crushRule"`
	Erasure     *PoolErasure    `json:"erasure,omitempty"`
	Filesystem  string          `json:"filesystem"`
	MinSize     int             `json:"minSize"`
	Name        string          `json:"name"`
	Object      string          `json:"object,omitempty"`
	Overwrites  bool            `json:"overwrites"`
	PGNum       int             `json:"pgNum"`
	Quota       PoolQuota       `json:"quota"`
	Role        string          `json:"role"`
	Size        int             `json:"size"`
	Type        string          `json:"type"`
}

type Client struct {
	Access        string            `json:"access"`
	Caps          map[string]string `json:"caps"`
	DataPools     []string          `json:"dataPools"`
	Filesystem    string            `json:"filesystem"`
	Group         string            `json:"group"`
	Name          string            `json:"name"`
	Pool          string            `json:"pool"`
	Subvolume     string            `json:"subvolume"`
	SubvolumePath string            `json:"subvolumePath,omitempty"`
}

type RBDImage struct {
	DataPool  string   `json:"dataPool"`
	Features  []string `json:"features"`
	Name      string   `json:"name"`
	Pool      string   `json:"pool"`
	SizeBytes int64    `json:"sizeBytes"`
}

type FilesystemGroup struct {
	GID       int    `json:"gid"`
	Mode      string `json:"mode"`
	Name      string `json:"name"`
	Pool      string `json:"pool"`
	SizeBytes int64  `json:"sizeBytes"`
	UID       int    `json:"uid"`
}

type Filesystem struct {
	ActiveCount        int               `json:"activeCount"`
	DataPools          []string          `json:"dataPools"`
	DefaultDataPool    string            `json:"defaultDataPool"`
	Groups             []FilesystemGroup `json:"groups"`
	MDSService         string            `json:"mdsService"`
	MetadataPool       string            `json:"metadataPool"`
	Name               string            `json:"name"`
	StandbyCountWanted int               `json:"standbyCountWanted"`
	StandbyReplay      bool              `json:"standbyReplay"`
}

type Subvolume struct {
	Filesystem string `json:"filesystem"`
	GID        int    `json:"gid"`
	Group      string `json:"group"`
	Mode       string `json:"mode"`
	Name       string `json:"name"`
	Pool       string `json:"pool"`
	SizeBytes  int64  `json:"sizeBytes"`
	UID        int    `json:"uid"`
}

type nativePlacement struct {
	Count        *int64   `json:"count,omitempty"`
	CountPerHost *int64   `json:"count_per_host,omitempty"`
	Hosts        []string `json:"hosts"`
}
type nativePath struct {
	Class string
	Path  string
}
type nativePathRecord struct {
	CrushDeviceClass string `json:"crush_device_class"`
	Path             string `json:"path"`
}

func (p nativePath) MarshalJSON() ([]byte, error) {
	if p.Class == "" {
		return json.Marshal(p.Path)
	}
	return json.Marshal(nativePathRecord{CrushDeviceClass: p.Class, Path: p.Path})
}

func (p *nativePath) UnmarshalJSON(data []byte) error {
	if path, err := reconciliation.DecodeEvidence[string](data, 4096, "Ceph native OSD path"); err == nil {
		*p = nativePath{Path: path}
		return nil
	}
	record, err := reconciliation.DecodeEvidence[nativePathRecord](data, 4096, "Ceph native OSD path")
	if err != nil {
		return err
	}
	if record.CrushDeviceClass == "" || record.Path == "" {
		return errors.New("a native OSD path record carries no path or no crush_device_class")
	}
	*p = nativePath{Class: record.CrushDeviceClass, Path: record.Path}
	return nil
}

func nativePaths(paths api.Value) []nativePath {
	out := []nativePath{}
	for _, path := range paths.Items() {
		if path.Type() == api.Mapping {
			out = append(out, nativePath{Class: path.Get("crush_device_class").Text(), Path: path.Get("path").Text()})
		} else {
			out = append(out, nativePath{Path: path.Text()})
		}
	}
	return out
}

type nativeDevices struct {
	Paths []nativePath `json:"paths"`
}
type nativeSpec struct {
	CrushDeviceClass string              `json:"crush_device_class,omitempty"`
	CrushLocations   map[string][]string `json:"crush_locations,omitempty"`
	DataDevices      *nativeDevices      `json:"data_devices,omitempty"`
	DBDevices        *nativeDevices      `json:"db_devices,omitempty"`
	Encrypted        bool                `json:"encrypted,omitempty"`
	TPM2             bool                `json:"tpm2,omitempty"`
	WALDevices       *nativeDevices      `json:"wal_devices,omitempty"`
}
type nativeService struct {
	Placement   nativePlacement `json:"placement"`
	ServiceID   string          `json:"service_id,omitempty"`
	ServiceType string          `json:"service_type"`
	Spec        *nativeSpec     `json:"spec,omitempty"`
}

const DefaultPackageRepository = "https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/9/rhel9/x86_64"

const DefaultPackageRepositoryKey = "https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/RPM-GPG-KEY-IBM-CEPH"

type DelegatedService struct {
	Hosts []string `json:"hosts"`
	Name  string   `json:"name"`
}

type AuxiliaryReference struct {
	Image string `json:"image"`
	Name  string `json:"name"`
}

type Security struct {
	CephXKeyType string `json:"cephxKeyType,omitempty"`
	FIPS         bool   `json:"fips"`
}

type Request struct {
	Action                   string                       `json:"action"`
	AnsiblePackageVersion    string                       `json:"ansiblePackageVersion"`
	Auxiliary                []AuxiliaryReference         `json:"auxiliary,omitempty"`
	Bootstrap                string                       `json:"bootstrap"`
	CallHome                 string                       `json:"callHome"`
	CallHomeProxy            string                       `json:"callHomeProxy,omitempty"`
	Cephadm                  Tool                         `json:"cephadm"`
	Client                   *Client                      `json:"client,omitempty"`
	Cluster                  string                       `json:"cluster"`
	ClusterKeyRef            string                       `json:"clusterKeyRef"`
	ClusterNetworks          []string                     `json:"clusterNetworks"`
	ClusterSSHTransport      string                       `json:"clusterSSHTransport"`
	ClusterSSHUser           string                       `json:"clusterSSHUser"`
	Config                   map[string]map[string]string `json:"config,omitempty"`
	Controller               string                       `json:"controller"`
	Delegated                []DelegatedService           `json:"delegated,omitempty"`
	Filesystem               *Filesystem                  `json:"filesystem,omitempty"`
	FSID                     string                       `json:"fsid,omitempty"`
	Gateway                  *Gateway                     `json:"gateway,omitempty"`
	Hosts                    []Host                       `json:"hosts"`
	Image                    string                       `json:"image"`
	MonIP                    string                       `json:"monIP"`
	NFSExport                *NFSExport                   `json:"nfsExport,omitempty"`
	NFSGaneshaPackageVersion string                       `json:"nfsGaneshaPackageVersion,omitempty"`
	ObjectBucket             *ObjectBucket                `json:"objectBucket,omitempty"`
	ObjectUser               *ObjectUser                  `json:"objectUser,omitempty"`
	NVMeOF                   *NVMeOFSubsystem             `json:"nvmeof,omitempty"`
	Owner                    string                       `json:"owner,omitempty"`
	PackageRepository        string                       `json:"packageRepository"`
	PackageRepositoryKey     string                       `json:"packageRepositoryKey"`
	Packages                 *PackageRequest              `json:"packages,omitempty"`
	Policy                   *Policy                      `json:"policy,omitempty"`
	Pool                     *Pool                        `json:"pool,omitempty"`
	PublicNetworks           []string                     `json:"publicNetworks"`
	RBD                      *RBDImage                    `json:"rbd,omitempty"`
	Registry                 string                       `json:"registry"`
	RegistryProxy            string                       `json:"registryProxy,omitempty"`
	RegistryRef              string                       `json:"registryRef"`
	RegistryTrustBundleRef   string                       `json:"registryTrustBundleRef,omitempty"`
	Release                  string                       `json:"release"`
	Security                 *Security                    `json:"security,omitempty"`
	Service                  *ServiceUnit                 `json:"service,omitempty"`
	Services                 []json.RawMessage            `json:"services"`
	Settings                 *Settings                    `json:"settings,omitempty"`
	SingleHostDefaults       bool                         `json:"singleHostDefaults,omitempty"`
	Stretch                  *Stretch                     `json:"stretch,omitempty"`
	Subvolume                *Subvolume                   `json:"subvolume,omitempty"`
	Version                  string                       `json:"version"`
}

func (r Request) Canonical() ([]byte, error) { return reconciliation.Freeze(r, "Ceph") }

func (r Request) SecretReferences() []string {
	references := scopeOf(r).secretReferences()
	if r.Gateway != nil {
		for _, binding := range r.Gateway.Bindings {
			references = append(references, binding.SecretRef)
		}
		references = append(references, r.Gateway.authSecrets()...)
	}
	if r.Service != nil {
		for _, binding := range r.Service.Bindings {
			references = append(references, binding.SecretRef)
		}
	}
	if r.ObjectBucket != nil {
		references = append(references, r.ObjectBucket.CertificateRef)
	}
	return lifecycle.SecretNames(references...)
}
func DecodeRequest(data []byte) (Request, error) {
	return reconciliation.ThawVersion[Request](data, "Ceph", Version)
}

func scopeOf(r Request) ClusterScope {
	return ClusterScope{AnsiblePackageVersion: r.AnsiblePackageVersion, Auxiliary: r.Auxiliary, Bootstrap: r.Bootstrap, CallHome: r.CallHome, CallHomeProxy: r.CallHomeProxy, Cephadm: r.Cephadm, Cluster: r.Cluster,
		ClusterKeyRef: r.ClusterKeyRef, ClusterNetworks: r.ClusterNetworks, ClusterSSHTransport: r.ClusterSSHTransport, ClusterSSHUser: r.ClusterSSHUser,
		Security: r.Security, SingleHostDefaults: r.SingleHostDefaults, Config: r.Config, Controller: r.Controller, FSID: r.FSID, Hosts: r.Hosts, Image: r.Image, MonIP: r.MonIP,
		NFSGaneshaPackageVersion: r.NFSGaneshaPackageVersion, Owner: r.Owner, PackageRepository: r.PackageRepository, PackageRepositoryKey: r.PackageRepositoryKey, Packages: r.Packages,
		PublicNetworks: r.PublicNetworks, Registry: r.Registry, RegistryProxy: r.RegistryProxy, RegistryRef: r.RegistryRef, RegistryTrustBundleRef: r.RegistryTrustBundleRef, Release: r.Release, Services: r.Services, Stretch: r.Stretch, Version: r.Version}
}

func FSIDFor(operation, cluster string) string {
	d := sha256.Sum256([]byte("bootwright.ceph.incarnation-v1\x00" + operation + "\x00" + cluster))
	d[6] = (d[6] & 15) | 0x50
	d[8] = (d[8] & 63) | 0x80
	x := hex.EncodeToString(d[:16])
	return x[:8] + "-" + x[8:12] + "-" + x[12:16] + "-" + x[16:20] + "-" + x[20:]
}

const (
	distributionReason = "core Ceph realizes only the IBM Storage Ceph distribution"
	distributionRemedy = "select spec.distribution.ibm"
)

func (r *Request) sources(c api.Catalog, cluster api.Object) error {
	spec := cluster.Spec()
	r.PackageRepository = spec.Get("packageRepository").Text()
	r.PackageRepositoryKey = spec.Get("packageRepositoryKey").Text()
	if r.PackageRepository == "" {
		r.PackageRepository = DefaultPackageRepository
		r.PackageRepositoryKey = DefaultPackageRepositoryKey
	}
	var err error
	if r.RegistryProxy, err = registryProxy(c, cluster, r.Registry); err != nil {
		return err
	}
	r.CallHomeProxy, err = callHomeProxy(c, cluster)
	return err
}

func baseRequest(c api.Catalog, cluster api.Object, contextName string) (Request, error) {
	return baseRequestForContext(c, cluster, substrate.LibvirtIdentity{Context: contextName})
}

func baseRequestForContext(c api.Catalog, cluster api.Object, identity substrate.LibvirtIdentity) (Request, error) {
	spec := cluster.Spec()
	if api.CephDistribution(spec) != "ibm" {
		return Request{}, cephUnsupportedProfile.Fail(distributionReason, distributionRemedy)
	}
	if err := unresolvedIngressBackend(cluster); err != nil {
		return Request{}, err
	}
	base, imageVersion := spec.Get("image", "base").Text(), spec.Get("image", "version").Text()
	reference := base + ":" + imageVersion
	if ValidImageDigest(imageVersion) {
		reference = base + "@" + imageVersion
	}
	ent, _ := c.Find(api.Entitlement, spec.Get("entitlementRef").Text())
	if !ent.Spec().Get("license", "accept").Bool() {
		return Request{}, cephLicenseUnaccepted.Fail("the selected IBM license has not been accepted", "review the provider license and set license.accept on the declared Entitlement")
	}
	if registry := ent.Spec().Get("registry", "url").Text(); base != registry && !strings.HasPrefix(base, registry+"/") {
		return Request{}, cephImageInvalid.Fail("the Entitlement registry does not match the selected Ceph image registry", "set the Entitlement registry.url to the selected image registry")
	}
	registry, _, _ := strings.Cut(ent.Spec().Get("registry", "url").Text(), "/")
	if !strings.HasPrefix(base, registry+"/") {
		return Request{}, cephImageInvalid.Fail("the Ceph image base names only the Entitlement registry host, not a repository under it", "set ceph.image.base to a repository under the Entitlement registry, such as "+registry+"/<repository>")
	}
	r := Request{Version: Version, Action: "cluster", Cluster: cluster.Name(), Image: reference,
		Cephadm: Tool{Path: "/usr/sbin/cephadm", PackageVersion: spec.Get("packageVersion").Text()}, Release: spec.Get("release").Text(), AnsiblePackageVersion: spec.Get("cephadm", "ansible", "packageVersion").Text(), NFSGaneshaPackageVersion: spec.Get("nfsGanesha", "packageVersion").Text(),
		ClusterSSHUser: spec.Get("cephadm", "clusterSSH", "user").Text(), ClusterKeyRef: spec.Get("cephadm", "clusterSSH", "keyRef").Text(),
		RegistryRef: ent.Spec().Get("registry", "credentialsRef").Text(), RegistryTrustBundleRef: ent.Spec().Get("registry", "trustBundleRef").Text(), Registry: registry, CallHome: spec.Get("distribution", "ibm", "callHome").Text(),
		PublicNetworks: spec.Get("networks", "publicCIDRs").Strings(), ClusterNetworks: spec.Get("networks", "clusterCIDRs").Strings(), Hosts: []Host{}, Services: []json.RawMessage{}}
	authored, err := authoredAuxiliary(c, cluster)
	if err != nil {
		return Request{}, err
	}
	for _, a := range authored {
		r.Auxiliary = append(r.Auxiliary, AuxiliaryReference{Name: a.Name, Image: a.Image})
	}
	if err := r.sources(c, cluster); err != nil {
		return Request{}, err
	}
	r.ClusterSSHTransport = spec.Get("cephadm", "clusterSSH", "transport").Text()
	if r.ClusterSSHTransport == "" {
		r.ClusterSSHTransport = PinnedTransport
	}
	if r.ClusterSSHTransport != "native" && r.ClusterSSHTransport != "verifiedTunnel" {
		return Request{}, failure("api.invariant", "unknown Ceph SSH transport", "select native or verifiedTunnel; each transport requires artifact qualification")
	}
	if r.ClusterSSHUser == "" || r.ClusterKeyRef == "" || r.RegistryRef == "" {
		return Request{}, cephUnsupportedProfile.Fail("the requested Ceph trust profile is not implemented by the core adapter", "declare the cluster SSH key and registry entitlement")
	}
	r.Stretch = stretchOf(cluster)
	if r.Security, err = securityPolicy(c, spec, r.ClusterKeyRef); err != nil {
		return Request{}, err
	}
	if len(r.PublicNetworks) == 0 {
		return Request{}, failure("api.required", "core Ceph requires an explicit public network", "declare ceph.networks.publicCIDRs")
	}
	config, configIssues := cephcluster.CoreCephConfig(spec)
	if len(configIssues) != 0 {
		issue := configIssues[0]
		return Request{}, failure(issue.Code, issue.Message, issue.Remediation)
	}
	r.Config = config
	r.SingleHostDefaults = spec.Get("cephadm", "bootstrap", "singleHostDefaults").Bool()
	for _, binding := range spec.Get("serviceBindings").Items() {
		if ref := binding.Get("serviceRef").Text(); !gatewayExecuted(c, cluster, ref) && !unitBinding(cluster, binding) {
			return Request{}, unrealizedBinding(ref)
		}
	}
	if err := bindHostsForContext(&r, c, cluster, identity); err != nil {
		return Request{}, err
	}
	if err := locateHosts(&r, c, cluster); err != nil {
		return Request{}, err
	}
	if err := validateHostEndpoints(r); err != nil {
		return Request{}, err
	}
	if err := projectServices(&r, cluster); err != nil {
		return Request{}, err
	}
	if err := delegateChildServices(&r, c, cluster); err != nil {
		return Request{}, err
	}

	selectDevices(&r)
	if err := singleHostProfile(r); err != nil {
		return Request{}, err
	}
	if err := uniquePhysicalDevices(r.Hosts); err != nil {
		return Request{}, err
	}
	return r, nil
}

func delegateChildServices(r *Request, c api.Catalog, cluster api.Object) error {
	delegated, err := smbDelegated(c, cluster)
	if err != nil {
		return err
	}
	r.Delegated = append(append(r.Delegated, delegated...), signOnSlot(cluster, hostNames(*r))...)
	r.Delegated = append(r.Delegated, DelegatedService{Name: "crash", Hosts: hostNames(*r)})
	slices.SortStableFunc(r.Delegated, func(a, b DelegatedService) int { return strings.Compare(a.Name, b.Name) })
	return nil
}

func singleHostProfile(r Request) error {
	if !r.SingleHostDefaults {
		return nil
	}
	if len(r.Hosts) != 1 || r.Stretch != nil {
		return failure("api.invariant", "single-host defaults require exactly one non-stretch node", "use exactly one topology node without stretch")
	}
	if len(r.Hosts[0].Devices) < 2 {
		return failure("api.invariant", "single-host testing requires at least two explicitly selected OSD data disks", "declare at least two distinct data disks and select them in the OSD service")
	}
	return nil
}

func bindHosts(r *Request, c api.Catalog, cluster api.Object, contextName string) error {
	return bindHostsForContext(r, c, cluster, substrate.LibvirtIdentity{Context: contextName})
}

func bindHostsForContext(r *Request, c api.Catalog, cluster api.Object, identity substrate.LibvirtIdentity) error {
	spec := cluster.Spec()
	tiebreaker := spec.Get("topology", "stretch", "tiebreaker", "node").Text()
	for _, node := range spec.Get("topology", "nodes").Items() {
		view, _ := c.Machine(node.Get("machineRef").Text())
		m := view.Object
		if arm := substrate.MachineArm(c, m); arm != "" && !substrate.SupportsClusterMachines(arm) {
			return cephUnsupportedTopology.Fail(m.Identity()+" uses a substrate without Ceph host support", "select hosts on a qualified storage substrate or remove "+cluster.Identity()+" from the Environment")
		}
		if view.Provided {
			if err := bindProvidedHost(r, c, m, node, tiebreaker, spec.Get("cephadm", "bootstrap", "nodeRef").Text(), spec.Get("cephadm", "addressRef").Text()); err != nil {
				return err
			}
			continue
		}
		if r.Security != nil && r.Security.FIPS {
			profile, found := c.Find(api.MachineInstallProfile, view.InstallProfileRef)
			if !found || !machine.Installed(m) || !profile.Spec().Get("customizations", "security", "fips", "enabled").Bool() {
				return failure("api.invariant", "FIPS Ceph requires an installed FIPS profile on Machine/"+m.Name(), "enable customizations.security.fips.enabled on every Ceph Machine's install profile")
			}
		}
		ssh, ok := machine.SSH(m)
		provider, _ := c.Find(api.InfraProvider, view.ProviderRef)
		if !ok || !machine.Installed(m) || !substrate.IsRealized(provider) || ssh.PrivateKeyRef == "" || ssh.PasswordRef != "" || ssh.OperatorIdentity || ssh.User != r.ClusterSSHUser || ssh.PrivateKeyRef == r.ClusterKeyRef {
			return cephUnsupportedTopology.Fail("core Ceph requires installed managed hosts and separate fleet and cluster SSH keys", "use the three-node libvirt Ceph example and distinct fleet and orchestration identities")
		}
		if len(r.Hosts) > 0 && ssh.PrivateKeyRef != r.Hosts[0].SSHKeyRef {
			return cephUnsupportedTopology.Fail("core Ceph currently requires one fleet SSH key for its guests", "declare a shared fleet identity distinct from the native cluster identity")
		}
		name := cephcluster.NativeHostname(node)
		fqdn := ""
		for _, a := range m.Spec().Get("network", "addresses").Items() {
			if a.Get("name").Text() == "fqdn" {
				fqdn = a.Get("address").Text()
			}
		}
		if fqdn != "" && name != fqdn {
			return failure("api.invariant", "native Ceph hostname differs from the installed Machine hostname", "set topology.nodes[].fqdn to the Machine's declared fqdn")
		}
		hostKeyRef := m.Spec().Get("os", "install", "hostKeyRef").Text()
		if ssh.KnownHostsRef != "" {
			return cephUnsupportedTopology.Fail("core Ceph requires its owned managed installation's verified host key", "use captured installation evidence; do not substitute an unrelated knownHostsRef")
		}
		h := Host{Name: name, Machine: m.Name(), Address: ssh.Address, User: ssh.User, Port: ssh.Port, Devices: []Device{}, Labels: node.Get("labels").Strings(), Location: map[string]string{}, SSHKeyRef: ssh.PrivateKeyRef, HostKeyRef: hostKeyRef}
		h.Physical = substrate.RealizesPhysicalNICs(provider)
		var err error
		if h.Physical {
			h.RetainRoot = !machine.RootEraseSelected(m)
			h.RootSerial = substrate.MachineRootDeviceHints(m).SerialNumber
			h.RootWWN = substrate.MachineRootDeviceHints(m).WWN
			if path := substrate.RootDevicePath(c, m); strings.HasPrefix(path, "/dev/disk/by-id/wwn-0x") {
				h.RootWWN = strings.TrimPrefix(path, "/dev/disk/by-id/wwn-")
			}
			h.Devices, err = physicalDevices(c, cluster, m, name)
		} else {
			h.Devices, err = virtualDevices(c, m, identity)
		}
		if err != nil {
			return err
		}
		r.Hosts = append(r.Hosts, h)
		if err := bindEnrollmentAddress(r, spec, node, cluster, m, name, ssh.Address); err != nil {
			return err
		}
	}
	if len(r.Hosts) > hostBound(r.Stretch != nil) {
		return clusterBudgetFailure(r.Cluster, len(r.Hosts), r.Stretch != nil)
	}
	slices.SortFunc(r.Hosts, func(a, b Host) int { return strings.Compare(a.Name, b.Name) })
	if (!r.SingleHostDefaults && len(r.Hosts) < 3) || r.Bootstrap == "" {
		return cephUnsupportedTopology.Fail("the core IBM profile requires at least three owned hosts and a bootstrap host", "declare a provider-supported topology with at least three hosts")
	}
	return nil
}

func bindEnrollmentAddress(r *Request, spec, node api.Value, cluster, m api.Object, name, address string) error {
	addressRef := spec.Get("cephadm", "addressRef").Text()
	if node.Get("name").Text() == spec.Get("cephadm", "bootstrap", "nodeRef").Text() {
		if v := spec.Get("cephadm", "bootstrap", "addressRef").Text(); v != "" {
			addressRef = v
		}
		r.Bootstrap = name
		r.MonIP = address
		if addressRef != "" {
			var err error
			r.MonIP, err = infrastructureservices.ResolveAddress(m, addressRef)
			if err != nil {
				return err
			}
			if r.MonIP != address {
				return cephUnsupportedTopology.Fail("CephCluster "+cluster.Name()+" spec.cephadm.bootstrap.addressRef (or inherited spec.cephadm.addressRef) resolves separately from Machine "+m.Name()+" fleet SSH", "select an addressRef resolving to the Machine access.ssh.addressRef address; separate bootstrap enrollment addresses are not implemented")
			}
		}
	} else if addressRef != "" {
		resolved, err := infrastructureservices.ResolveAddress(m, addressRef)
		if err != nil {
			return err
		}
		if resolved != address {
			return cephUnsupportedTopology.Fail("CephCluster "+cluster.Name()+" spec.cephadm.addressRef resolves separately from Machine "+m.Name()+" fleet SSH", "select an addressRef resolving to the Machine access.ssh.addressRef address; separate orchestration addresses are not implemented")
		}
	}
	return nil
}

// selectDevices narrows destructive custody to the disks selected by native
// OSD documents. Other declared data disks never enter the Ceph envelope.
func selectDevices(r *Request) {
	selected := map[string]map[string]bool{}
	for _, raw := range r.Services {
		svc, err := reconciliation.DecodeEvidence[nativeService](raw, 60*1024, "Ceph native service")
		if err != nil || svc.ServiceType != "osd" || svc.Spec == nil {
			continue
		}
		for _, host := range svc.Placement.Hosts {
			if selected[host] == nil {
				selected[host] = map[string]bool{}
			}
			for _, path := range osdPaths(svc.Spec, false) {
				selected[host][path] = true
			}
		}
	}
	for i := range r.Hosts {
		devices := []Device{}
		for _, d := range r.Hosts[i].Devices {
			if selected[r.Hosts[i].Name][d.Path] || !r.Hosts[i].Physical && selected[r.Hosts[i].Name][substrate.VirtioDiskAlias(d.Serial)] {
				devices = append(devices, d)
			}
		}
		r.Hosts[i].Devices = devices
	}
}

func checkDevices(r Request, names []string, cluster api.Object, service api.Value) error {
	osd := cephcluster.NativeServiceName(service)
	for _, field := range service.Get("spec").Fields() {
		if !slices.Contains([]string{"data_devices", "db_devices", "wal_devices", "encrypted", "tpm2", "osds_per_device", "crush_device_class"}, field.Name) {
			return cephUnsupportedDisk.Fail("OSD service "+osd+" sets spec."+field.Name+", an OSD allocation option the core adapter does not model", "remove spec."+field.Name+" and use explicit data, DB and WAL paths and one OSD per data disk")
		}
	}
	if service.Get("spec", "osds_per_device").Present() && service.Get("spec", "osds_per_device").Text() != "1" {
		return cephUnsupportedDisk.Fail("core OSDs require one OSD per data device", "omit osds_per_device or set it to 1")
	}
	if service.Get("spec", "tpm2").Bool() && !service.Get("spec", "encrypted").Bool() {
		return failure("api.invariant", "TPM2 OSDs require encryption", "set encrypted: true")
	}
	paths := []string{}
	classes := map[string]bool{}
	for _, field := range []string{"data_devices", "db_devices", "wal_devices"} {
		selector := service.Get("spec", field)
		if field != "data_devices" && !selector.Present() {
			continue
		}
		if !selector.Has("paths") || selector.Len() != 1 || len(selector.Get("paths").Items()) == 0 {
			return cephUnsupportedDisk.Fail("core OSDs require explicit device paths", "use nonempty data_devices.paths, db_devices.paths and wal_devices.paths without filters")
		}
		for i, path := range selector.Get("paths").Items() {
			member := field + ".paths[" + strconv.Itoa(i) + "]"
			if path.Type() == api.Mapping && field == "data_devices" {
				class := cmp.Or(path.Get("crush_device_class").Text(), service.Get("spec", "crush_device_class").Text())
				classes[class] = true
				paths = append(paths, path.Get("path").Text())
				continue
			}
			if path.Type() != api.String {
				return cephUnsupportedDisk.Fail("OSD service "+osd+" declares "+member+" as something other than a plain device string", "use plain owned data-disk paths: /dev/sd* for explicit-media disks, /dev/vd* otherwise")
			}
			if field == "data_devices" {
				classes[service.Get("spec", "crush_device_class").Text()] = true
			}
			paths = append(paths, path.Text())
		}
	}
	if len(classes) > 1 && (service.Get("spec", "db_devices").Present() || service.Get("spec", "wal_devices").Present()) {
		return cephUnsupportedDisk.Fail("OSD service "+osd+" gives its data devices more than one CRUSH device class and declares db_devices or wal_devices; the core adapter submits one native OSD document per class, and those documents cannot share DB or WAL devices",
			"declare one OSD service per device class, each with its own db_devices and wal_devices")
	}
	seenPaths := map[string]bool{}
	for _, path := range paths {
		if seenPaths[path] {
			return failure("api.invariant", "OSD data, DB and WAL paths overlap", "select distinct explicit devices for every OSD allocation")
		}
		seenPaths[path] = true
	}
	count, hasCount := service.Get("placement", "count").Int64()
	if hasCount && count != int64(len(names)) {
		return cephUnsupportedDisk.Fail("core OSD allocation requires every explicitly selected host", "omit OSD placement.count or match the full selected host set")
	}
	for _, n := range names {
		native := ""
		for _, node := range cluster.Spec().Get("topology", "nodes").Items() {
			if node.Get("name").Text() == n {
				native = cephcluster.NativeHostname(node)
			}
		}
		for _, p := range paths {
			found := false
			for _, h := range r.Hosts {
				if h.Name == native {
					for _, d := range h.Devices {
						if d.Path == p {
							found = true
						}
					}
				}
			}
			if !found {
				return failure("api.invariant", "an OSD path is not an owned libvirt data disk", "select a declared dataDisks path; root disks cannot become OSDs")
			}
		}
	}
	return nil
}

func hostRequirements(controller string, hosts ...Host) []reconciliation.ObjectRef {
	requires := []reconciliation.ObjectRef{}
	for _, host := range hosts {
		switch {
		case !host.Provided:
			requires = append(requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: host.Machine, Family: reconciliation.EveryBlock})
		case host.Machine != controller:
			requires = append(requires, reconciliation.ObjectRef{Kind: string(api.Machine), Object: host.Machine, Family: machine.HardwareFamily})
		}
	}
	return requires
}

func osdPaths(spec *nativeSpec, dataOnly bool) []string {
	paths := []string{}
	for i, devices := range []*nativeDevices{spec.DataDevices, spec.DBDevices, spec.WALDevices} {
		if devices == nil || dataOnly && i > 0 {
			continue
		}
		for _, path := range devices.Paths {
			paths = append(paths, path.Path)
		}
	}
	return paths
}

func dataDeviceSet(r Request) map[string]bool {
	selected := map[string]bool{}
	for _, raw := range r.Services {
		service, err := reconciliation.DecodeEvidence[nativeService](raw, 60*1024, "Ceph native service")
		if err != nil || service.ServiceType != "osd" || service.Spec == nil {
			continue
		}
		for _, host := range service.Placement.Hosts {
			for _, path := range osdPaths(service.Spec, true) {
				selected[host+"\x00"+path] = true
			}
		}
	}
	return selected
}

func securityPolicy(c api.Catalog, spec api.Value, keyRef string) (*Security, error) {
	policy := &Security{FIPS: spec.Get("security", "fips", "enabled").Bool(), CephXKeyType: spec.Get("security", "cephx", "keyType").Text()}
	if !policy.FIPS && policy.CephXKeyType == "" {
		return nil, nil
	}
	if policy.FIPS {
		key, found := c.Find(api.Secret, keyRef)
		if found && key.Spec().Has("source", "generated") {
			kind := key.Spec().Get("source", "generated", "keyType").Text()
			if kind == "" || kind == "ed25519" {
				return nil, failure("api.value", "FIPS Ceph refuses an Ed25519 cluster SSH key", "set the cluster key Secret's source.generated.keyType to ecdsaP256 or rsa")
			}
		}
	}
	return policy, nil
}

func virtualDevices(c api.Catalog, m api.Object, identity substrate.LibvirtIdentity) ([]Device, error) {
	disks, valid := identity.GuestDataDisks(c, m)
	if !valid {
		return nil, cephUnsupportedDisk.Fail("unsupported virtual data disk media or targets", "use supported profile disks and media")
	}
	devices := make([]Device, 0, len(disks))
	for _, disk := range disks {
		devices = append(devices, Device{Path: disk.Path, Serial: disk.Serial, SizeBytes: disk.SizeBytes, Rotational: disk.Rotational})
	}
	return devices, nil
}

func validateHostEndpoints(r Request) error {
	if r.ClusterSSHTransport != "verifiedTunnel" {
		return nil
	}
	seen := map[string]bool{}
	for _, host := range r.Hosts {
		address, err := netip.ParseAddr(host.Address)
		if err != nil || address.String() != host.Address || address.Zone() != "" || address.IsUnspecified() || address.IsMulticast() || seen[host.Address] {
			return cephUnsupportedTopology.Fail("verified Ceph transport requires distinct canonical IP endpoints", "declare one distinct canonical management IP per Ceph host")
		}
		seen[host.Address] = true
	}
	return nil
}
