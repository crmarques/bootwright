package v1alpha1

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type CephPlacementPolicySpec struct {
	ClusterRef       string          `json:"clusterRef"`
	CrushDeviceClass string          `json:"crushDeviceClass,omitempty"`
	Replicated       *CephReplicated `json:"replicated,omitempty"`
}

type CephPoolSpec struct {
	ClusterRef         string           `json:"clusterRef"`
	NativeName         string           `json:"nativeName,omitempty"`
	Role               string           `json:"role" enum:"rbd,cephfsMetadata,cephfsData,rgw"`
	PlacementPolicyRef string           `json:"placementPolicyRef,omitempty"`
	Replicated         *CephReplicated  `json:"replicated,omitempty"`
	Erasure            *CephErasure     `json:"erasure,omitempty"`
	Autoscale          *CephAutoscale   `json:"autoscale,omitempty"`
	Quota              *CephQuota       `json:"quota,omitempty"`
	Compression        *CephCompression `json:"compression,omitempty"`
}

type CephReplicated struct {
	Size    *int `json:"size,omitempty"`
	MinSize *int `json:"minSize,omitempty"`
}

type CephErasure struct {
	DataChunks       int    `json:"dataChunks"`
	CodingChunks     int    `json:"codingChunks"`
	Plugin           string `json:"plugin,omitempty" enum:"isa,jerasure"`
	CrushDeviceClass string `json:"crushDeviceClass,omitempty"`
	StripeUnit       *int   `json:"stripeUnit,omitempty"`
}

type CephAutoscale struct {
	Mode            string   `json:"mode,omitempty" enum:"on,off"`
	TargetSizeRatio *float64 `json:"targetSizeRatio,omitempty"`
	PGNumMin        *int     `json:"pgNumMin,omitempty"`
	Bulk            *bool    `json:"bulk,omitempty"`
}

type CephQuota struct {
	MaxBytes   *int64 `json:"maxBytes,omitempty"`
	MaxObjects *int64 `json:"maxObjects,omitempty"`
}

type CephCompression struct {
	Mode      string `json:"mode,omitempty" enum:"none,passive,aggressive,force"`
	Algorithm string `json:"algorithm,omitempty" enum:"lz4,snappy,zlib,zstd"`
}

func (s CephPoolSpec) validate() error {
	if s.NativeName != "" && !validName(s.NativeName) {
		return fmt.Errorf("spec.nativeName must be a DNS label")
	}
	if s.PlacementPolicyRef != "" && s.Replicated != nil {
		return fmt.Errorf("spec.placementPolicyRef conflicts with replicated")
	}
	if q := s.Quota; q != nil && (q.MaxBytes != nil && *q.MaxBytes < 0 || q.MaxObjects != nil && *q.MaxObjects < 0) {
		return fmt.Errorf("spec.quota cannot be negative")
	}
	if e := s.Erasure; e != nil {
		if s.Replicated != nil || s.PlacementPolicyRef != "" {
			return fmt.Errorf("spec.erasure conflicts with replicated and placementPolicyRef")
		}
		if e.DataChunks <= 0 || e.CodingChunks <= 0 {
			return fmt.Errorf("spec.erasure requires positive dataChunks and codingChunks")
		}
		if e.StripeUnit != nil && (*e.StripeUnit <= 0 || *e.StripeUnit%4096 != 0) {
			return fmt.Errorf("spec.erasure.stripeUnit must be a positive multiple of 4096")
		}
	}
	if a := s.Autoscale; a != nil {
		if a.TargetSizeRatio != nil && *a.TargetSizeRatio < 0 || a.PGNumMin != nil && *a.PGNumMin < 0 {
			return fmt.Errorf("spec.autoscale requires nonnegative targetSizeRatio and pgNumMin")
		}
	}
	return checkReplicaCounts(s.Replicated)
}

func (s CephPlacementPolicySpec) validate() error {
	return checkReplicaCounts(s.Replicated)
}

func checkReplicaCounts(r *CephReplicated) error {
	if r == nil {
		return nil
	}
	if r.Size != nil && *r.Size < 2 || r.MinSize != nil && *r.MinSize < 2 {
		return fmt.Errorf("spec.replicated requires replica counts of at least two")
	}
	if r.Size != nil && r.MinSize != nil && *r.Size < *r.MinSize {
		return fmt.Errorf("spec.replicated.minSize exceeds size")
	}
	return nil
}

type CephFilesystemSpec struct {
	ClusterRef             string               `json:"clusterRef"`
	MetadataPoolRef        string               `json:"metadataPoolRef"`
	DefaultDataPoolRef     string               `json:"defaultDataPoolRef"`
	AdditionalDataPoolRefs []string             `json:"additionalDataPoolRefs,omitzero"`
	MDS                    *CephMDS             `json:"mds,omitempty"`
	SubvolumeGroups        []CephSubvolumeGroup `json:"subvolumeGroups,omitzero"`
}

type CephMDS struct {
	ActiveCount        *int  `json:"activeCount,omitempty"`
	StandbyCountWanted *int  `json:"standbyCountWanted,omitempty"`
	StandbyReplay      *bool `json:"standbyReplay,omitempty"`
}

type CephSubvolumeGroup struct {
	Name          string `json:"name"`
	PoolLayoutRef string `json:"poolLayoutRef,omitempty"`
	Mode          string `json:"mode,omitempty"`
	UID           *int   `json:"uid,omitempty"`
	GID           *int   `json:"gid,omitempty"`
	SizeBytes     *int64 `json:"sizeBytes,omitempty"`
}

type CephSubvolumeSpec struct {
	ClusterRef    string `json:"clusterRef"`
	FilesystemRef string `json:"filesystemRef"`
	GroupRef      string `json:"groupRef,omitempty"`
	SizeBytes     *int64 `json:"sizeBytes,omitempty"`
	PoolLayoutRef string `json:"poolLayoutRef,omitempty"`
	UID           *int   `json:"uid,omitempty"`
	GID           *int   `json:"gid,omitempty"`
	Mode          string `json:"mode,omitempty"`
}

type CephRBDImageSpec struct {
	ClusterRef  string   `json:"clusterRef"`
	PoolRef     string   `json:"poolRef"`
	SizeBytes   int64    `json:"sizeBytes"`
	DataPoolRef string   `json:"dataPoolRef,omitempty"`
	Features    []string `json:"features,omitzero"`
}

var cephGroupName = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// SeparateDataPool returns only the additional pool that needs its own
// grant and native data-pool argument.
func (s CephRBDImageSpec) SeparateDataPool() string {
	if s.DataPoolRef == s.PoolRef {
		return ""
	}
	return s.DataPoolRef
}

// GroupPool returns the inherited layout or an empty name for an unknown group.
func (s CephFilesystemSpec) GroupPool(group string) string {
	if group == "" {
		return s.DefaultDataPoolRef
	}
	for _, g := range s.SubvolumeGroups {
		if g.Name == group {
			if g.PoolLayoutRef != "" {
				return g.PoolLayoutRef
			}
			return s.DefaultDataPoolRef
		}
	}
	return ""
}

func (s CephFilesystemSpec) hasDataPool(ref string) bool {
	return ref == s.DefaultDataPoolRef || slices.Contains(s.AdditionalDataPoolRefs, ref)
}

func (s CephFilesystemSpec) validate() error {
	if slices.Contains(s.AdditionalDataPoolRefs, s.DefaultDataPoolRef) {
		return fmt.Errorf("spec.additionalDataPoolRefs must exclude defaultDataPoolRef")
	}
	if m := s.MDS; m != nil && (m.ActiveCount != nil && *m.ActiveCount < 1 || m.StandbyCountWanted != nil && *m.StandbyCountWanted < 0) {
		return fmt.Errorf("spec.mds requires positive activeCount and nonnegative standbyCountWanted")
	}
	names := map[string]bool{"_nogroup": true, "_index": true, "_deleting": true, "_legacy": true}
	for i, g := range s.SubvolumeGroups {
		if !cephGroupName.MatchString(g.Name) || names[g.Name] {
			return fmt.Errorf("spec.subvolumeGroups[%d] has an invalid or repeated name", i)
		}
		names[g.Name] = true
		if g.SizeBytes != nil && *g.SizeBytes <= 0 {
			return fmt.Errorf("spec.subvolumeGroups[%d].sizeBytes must be positive", i)
		}
		if g.PoolLayoutRef != "" && !s.hasDataPool(g.PoolLayoutRef) {
			return fmt.Errorf("spec.subvolumeGroups[%d].poolLayoutRef must select an attached data pool", i)
		}
	}
	return nil
}

func (s CephSubvolumeSpec) validate() error {
	if s.SizeBytes != nil && *s.SizeBytes <= 0 {
		return fmt.Errorf("spec.sizeBytes must be positive")
	}
	return nil
}

func (s CephRBDImageSpec) validate() error {
	if s.SizeBytes <= 0 {
		return fmt.Errorf("spec.sizeBytes must be positive")
	}
	features := map[string]bool{}
	for _, feature := range s.Features {
		switch feature {
		case "layering", "exclusive-lock", "object-map", "fast-diff", "deep-flatten", "journaling":
		default:
			return fmt.Errorf("spec.features includes an unsupported feature")
		}
		if features[feature] {
			return fmt.Errorf("spec.features repeats a feature")
		}
		features[feature] = true
	}
	return nil
}

type CephClientSpec struct {
	ClusterRef    string `json:"clusterRef"`
	PoolRef       string `json:"poolRef,omitempty"`
	FilesystemRef string `json:"filesystemRef,omitempty"`
	SubvolumeRef  string `json:"subvolumeRef,omitempty"`
	Access        string `json:"access" enum:"readOnly,readWrite"`
}

func (s CephClientSpec) validate() error {
	if !exactlyOne(s.PoolRef != "", s.FilesystemRef != "", s.SubvolumeRef != "") {
		return fmt.Errorf("spec requires one of poolRef, filesystemRef or subvolumeRef")
	}
	return nil
}

type CephObjectGatewaySpec struct {
	ClusterRef     string                     `json:"clusterRef"`
	ServiceRef     string                     `json:"serviceRef"`
	Realm          string                     `json:"realm"`
	ZoneGroup      string                     `json:"zoneGroup"`
	Zone           string                     `json:"zone"`
	Pools          *CephGatewayPools          `json:"pools,omitempty"`
	Endpoint       *CephGatewayEndpoint       `json:"endpoint,omitempty"`
	Authentication *CephGatewayAuthentication `json:"authentication,omitempty"`
}

type CephGatewayPools struct {
	IndexPoolRef     string `json:"indexPoolRef,omitempty"`
	DataPoolRef      string `json:"dataPoolRef,omitempty"`
	DataExtraPoolRef string `json:"dataExtraPoolRef,omitempty"`
}

type CephGatewayEndpoint struct {
	FQDN string `json:"fqdn,omitempty"`
}

type CephGatewayAuthentication struct {
	LDAP *CephGatewayLDAP `json:"ldap,omitempty"`
	STS  *CephGatewaySTS  `json:"sts,omitempty"`
}

type CephGatewayLDAP struct {
	ServerRef       string    `json:"serverRef"`
	BindDN          string    `json:"bindDN"`
	BindPasswordRef string    `json:"bindPasswordRef"`
	Users           LDAPUsers `json:"users"`
}

type CephGatewaySTS struct {
	KeyRef string `json:"keyRef"`
}

// EndpointName resolves the same gateway name for DNS, certificates and S3.
func (s CephObjectGatewaySpec) EndpointName(name, clusters string) string {
	if s.Endpoint != nil && s.Endpoint.FQDN != "" {
		return s.Endpoint.FQDN
	}
	return name + "." + s.ClusterRef + "." + clusters
}

func (s CephObjectGatewaySpec) validate() error {
	if !strings.HasPrefix(s.ServiceRef, "rgw.") || !validName(s.Realm) || !validName(s.ZoneGroup) || !validName(s.Zone) {
		return fmt.Errorf("spec requires an RGW service reference and DNS labels for realm, zoneGroup and zone")
	}
	if e := s.Endpoint; e != nil && e.FQDN != "" && !validDomain(e.FQDN) {
		return fmt.Errorf("spec.endpoint.fqdn must be a DNS name")
	}
	if a := s.Authentication; a != nil && a.LDAP == nil && a.STS == nil {
		return fmt.Errorf("spec.authentication requires ldap or sts")
	}
	return nil
}

type CephObjectUserSpec struct {
	ClusterRef       string `json:"clusterRef"`
	ObjectGatewayRef string `json:"objectGatewayRef"`
	AccessKeyRef     string `json:"accessKeyRef"`
	DisplayName      string `json:"displayName,omitempty"`
}

func (s CephObjectUserSpec) validate() error {
	if len(s.DisplayName) > 256 || strings.HasPrefix(s.DisplayName, "-") || strings.IndexFunc(s.DisplayName, unicode.IsControl) >= 0 || strings.ContainsAny(s.DisplayName, "\u2028\u2029") {
		return fmt.Errorf("spec.displayName must be at most 256 bytes without controls, line breaks or a leading dash")
	}
	return nil
}

type CephObjectBucketSpec struct {
	ClusterRef       string         `json:"clusterRef"`
	ObjectGatewayRef string         `json:"objectGatewayRef"`
	OwnerRef         string         `json:"ownerRef"`
	Policy           map[string]any `json:"policy,omitzero" explicit:"*"`
}

func (s CephObjectBucketSpec) validate() error {
	if s.Policy == nil {
		return nil
	}
	data, err := json.Marshal(s.Policy)
	version, _ := s.Policy["Version"].(string)
	statements, _ := s.Policy["Statement"].([]any)
	statement, _ := s.Policy["Statement"].(map[string]any)
	if err != nil || len(data) > 65536 || version == "" || len(statements)+len(statement) == 0 {
		return fmt.Errorf("spec.policy requires Version and a nonempty Statement within 65536 JSON bytes")
	}
	return nil
}

type CephNFSExportSpec struct {
	ClusterRef    string         `json:"clusterRef"`
	ServiceRef    string         `json:"serviceRef"`
	FilesystemRef string         `json:"filesystemRef,omitempty"`
	SubvolumeRef  string         `json:"subvolumeRef,omitempty"`
	Native        map[string]any `json:"native" explicit:"*"`
}

func (s CephNFSExportSpec) validate() error {
	if !exactlyOne(s.FilesystemRef != "", s.SubvolumeRef != "") {
		return fmt.Errorf("spec requires one of filesystemRef or subvolumeRef")
	}

	if !strings.HasPrefix(s.ServiceRef, "nfs.") || hasCephCredential(s.Native) {
		return fmt.Errorf("spec requires an NFS service and no embedded credentials")
	}
	for _, key := range []string{"pseudo", "path"} {
		p, _ := s.Native[key].(string)
		if !path.IsAbs(p) || path.Clean(p) != p {
			return fmt.Errorf("spec.native.%s must be a clean absolute path", key)
		}
	}
	protocols, _ := s.Native["protocols"].([]any)
	transports, _ := s.Native["transports"].([]any)
	if len(protocols) != 1 || protocols[0] != 4 || len(transports) != 1 || transports[0] != "TCP" {
		return fmt.Errorf("spec.native requires NFSv4 over TCP")
	}
	if raw, ok := s.Native["sectype"]; ok {
		types, _ := raw.([]any)
		if len(types) != 1 || types[0] != "sys" && types[0] != "SYS" {
			return fmt.Errorf("spec.native.sectype allows only sys")
		}
	}
	return nil
}

type CephSMBResourceSpec struct {
	ClusterRef    string          `json:"clusterRef"`
	Native        map[string]any  `json:"native" explicit:"*"`
	SMBClusterRef string          `json:"smbClusterRef,omitempty"`
	FilesystemRef string          `json:"filesystemRef,omitempty"`
	SubvolumeRef  string          `json:"subvolumeRef,omitempty"`
	Secrets       []CephSMBSecret `json:"secrets,omitzero" explicit:"*"`
}

type CephSMBSecret struct {
	Path      string `json:"path"`
	SecretRef string `json:"secretRef"`
	Part      string `json:"part"`
}

// One native discriminator and key per FSID. A share's ID is local to
// its SMB cluster, while auth and users/groups are independently named.
func (s CephSMBResourceSpec) nativeKey() ([3]string, error) {
	kind, _ := s.Native["resource_type"].(string)
	idField := "cluster_id"
	switch kind {
	case "ceph.smb.cluster", "ceph.smb.share":
	case "ceph.smb.join.auth":
		idField = "auth_id"
	case "ceph.smb.usersgroups":
		idField = "users_groups_id"
	default:
		return [3]string{}, fmt.Errorf("spec.native.resource_type is missing or unsupported")
	}
	id, _ := s.Native[idField].(string)
	share := ""
	if kind == "ceph.smb.share" {
		share, _ = s.Native["share_id"].(string)
	}
	if id == "" || kind == "ceph.smb.share" && share == "" {
		return [3]string{}, fmt.Errorf("spec.native is missing its SMB resource identity")
	}
	return [3]string{kind, id, share}, nil
}

func (s CephSMBResourceSpec) validate() error {
	if hasCephCredential(s.Native) {
		return fmt.Errorf("spec.native must bind credentials through secrets")
	}
	if intent, ok := s.Native["intent"]; ok && intent != "present" {
		return fmt.Errorf("spec.native.intent may only request present")
	}
	key, err := s.nativeKey()
	if err != nil {
		return err
	}
	if key[0] != "ceph.smb.share" && (s.SMBClusterRef != "" || s.FilesystemRef != "" || s.SubvolumeRef != "") {
		return fmt.Errorf("only an SMB share accepts cluster and backing references")
	}
	passwords := map[string]bool{}
	switch key[0] {
	case "ceph.smb.share":
		if s.SMBClusterRef == "" || !exactlyOne(s.FilesystemRef != "", s.SubvolumeRef != "") {
			return fmt.Errorf("an SMB share requires smbClusterRef and one backing reference")
		}
	case "ceph.smb.join.auth":
		auth, _ := s.Native["auth"].(map[string]any)
		if user, _ := auth["username"].(string); user == "" {
			return fmt.Errorf("spec.native.auth.username is required")
		}
		passwords["/auth/password"] = true
	case "ceph.smb.usersgroups":
		values, _ := s.Native["values"].(map[string]any)
		users, _ := values["users"].([]any)
		if len(users) == 0 {
			return fmt.Errorf("spec.native.values.users must declare users")
		}
		for i, user := range users {
			if _, ok := user.(map[string]any); !ok {
				return fmt.Errorf("spec.native.values.users[%d] requires an object", i)
			}
			passwords[fmt.Sprintf("/values/users/%d/password", i)] = true
		}
	}
	for i, b := range s.Secrets {
		if !passwords[b.Path] {
			return fmt.Errorf("spec.secrets[%d].path is invalid or repeated for this resource", i)
		}
		delete(passwords, b.Path)
	}
	if len(passwords) > 0 {
		return fmt.Errorf("spec.secrets requires one binding per password")
	}
	return nil
}

type CephNVMeoFSubsystemSpec struct {
	ClusterRef   string                `json:"clusterRef"`
	ServiceRef   string                `json:"serviceRef"`
	NQN          string                `json:"nqn"`
	ListenerPort *int                  `json:"listenerPort,omitempty"`
	Hosts        []string              `json:"hosts" explicit:"*"`
	Namespaces   []CephNVMeoFNamespace `json:"namespaces"`
}

type CephNVMeoFNamespace struct {
	NSID     int64  `json:"nsid"`
	ImageRef string `json:"imageRef"`
}

func (s CephNVMeoFSubsystemSpec) validate() error {
	if !strings.HasPrefix(s.ServiceRef, "nvmeof.") || len(s.Hosts) == 0 || len(s.Namespaces) == 0 {
		return fmt.Errorf("spec requires an NVMe-oF service, hosts and namespaces")
	}
	if s.ListenerPort != nil && (*s.ListenerPort < 1 || *s.ListenerPort > 65535) {
		return fmt.Errorf("spec.listenerPort must be between 1 and 65535")
	}
	hosts := map[string]bool{}
	for _, host := range s.Hosts {
		if hosts[host] || host == "" || strings.Contains(host, "*") {
			return fmt.Errorf("spec.hosts requires distinct hosts without wildcards")
		}
		hosts[host] = true
	}
	ids := make(map[int64]bool)
	images := make(map[string]bool)
	for i, ns := range s.Namespaces {
		if ns.NSID < 1 || ns.NSID >= 4294967295 || ids[ns.NSID] || images[ns.ImageRef] {
			return fmt.Errorf("spec.namespaces[%d] requires a valid unique nsid and unique imageRef", i)
		}
		ids[ns.NSID], images[ns.ImageRef] = true, true
	}
	return nil
}

type CephReplicationSpec struct {
	ClusterRef     string         `json:"clusterRef"`
	PeerClusterRef string         `json:"peerClusterRef"`
	PoolPairs      []CephPoolPair `json:"poolPairs"`
}

type CephPoolPair struct {
	PoolRef     string   `json:"poolRef"`
	PeerPoolRef string   `json:"peerPoolRef"`
	Mode        string   `json:"mode" enum:"image,pool"`
	ImageRefs   []string `json:"imageRefs,omitzero"`
}

func (s CephReplicationSpec) validate() error {
	if s.ClusterRef == s.PeerClusterRef {
		return fmt.Errorf("spec.peerClusterRef must select a different cluster")
	}
	if len(s.PoolPairs) == 0 {
		return fmt.Errorf("spec.poolPairs requires at least one pair")
	}
	primary, peer := map[string]bool{}, map[string]bool{}
	for i, p := range s.PoolPairs {
		if primary[p.PoolRef] || peer[p.PeerPoolRef] {
			return fmt.Errorf("spec.poolPairs[%d] repeats a pool", i)
		}
		primary[p.PoolRef], peer[p.PeerPoolRef] = true, true
		if p.Mode == "image" && len(p.ImageRefs) == 0 || p.Mode == "pool" && p.ImageRefs != nil {
			return fmt.Errorf("spec.poolPairs[%d].imageRefs must be nonempty in image mode and absent in pool mode", i)
		}
	}
	return nil
}
