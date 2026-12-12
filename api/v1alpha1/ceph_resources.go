package v1alpha1

import (
	"fmt"
	"slices"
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
	ClusterRef      string               `json:"clusterRef"`
	MetadataPoolRef string               `json:"metadataPoolRef"`
	DataPoolRefs    []string             `json:"dataPoolRefs"`
	MDS             *CephMDS             `json:"mds,omitempty"`
	SubvolumeGroups []CephSubvolumeGroup `json:"subvolumeGroups,omitzero"`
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
	Group         string `json:"group,omitempty"`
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
	ServiceID      string                     `json:"serviceID"`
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
	LDAPServerRef string `json:"ldapServerRef"`
}

type CephGatewaySTS struct {
	KeyRef string `json:"keyRef"`
}

func (s CephObjectGatewaySpec) validate() error {
	if a := s.Authentication; a != nil && a.LDAP == nil && a.STS == nil {
		return fmt.Errorf("spec.authentication requires ldap or sts")
	}
	return nil
}

type CephObjectUserSpec struct {
	ClusterRef       string `json:"clusterRef"`
	ObjectGatewayRef string `json:"objectGatewayRef"`
	KeyRef           string `json:"keyRef"`
	DisplayName      string `json:"displayName,omitempty"`
}

type CephObjectBucketSpec struct {
	ClusterRef       string         `json:"clusterRef"`
	ObjectGatewayRef string         `json:"objectGatewayRef"`
	OwnerRef         string         `json:"ownerRef"`
	Policy           map[string]any `json:"policy,omitzero"`
}

type CephNFSExportSpec struct {
	ClusterRef    string         `json:"clusterRef"`
	ServiceID     string         `json:"serviceID"`
	FilesystemRef string         `json:"filesystemRef,omitempty"`
	SubvolumeRef  string         `json:"subvolumeRef,omitempty"`
	Native        map[string]any `json:"native"`
}

func (s CephNFSExportSpec) validate() error {
	if !exactlyOne(s.FilesystemRef != "", s.SubvolumeRef != "") {
		return fmt.Errorf("spec requires one of filesystemRef or subvolumeRef")
	}
	return nil
}

type CephSMBResourceSpec struct {
	ClusterRef    string          `json:"clusterRef"`
	Native        map[string]any  `json:"native"`
	SMBClusterRef string          `json:"smbClusterRef,omitempty"`
	FilesystemRef string          `json:"filesystemRef,omitempty"`
	SubvolumeRef  string          `json:"subvolumeRef,omitempty"`
	Secrets       []CephSMBSecret `json:"secrets,omitzero"`
}

type CephSMBSecret struct {
	Path      string `json:"path"`
	SecretRef string `json:"secretRef"`
	Part      string `json:"part"`
}

func (s CephSMBResourceSpec) validate() error {
	if hasCephCredential(s.Native) {
		return fmt.Errorf("spec.native must bind credentials through secrets")
	}
	if s.Native["intent"] == "removed" {
		return fmt.Errorf("spec.native.intent cannot request removal")
	}
	switch s.Native["resource_type"] {
	case "ceph.smb.share":
		if s.SMBClusterRef == "" || !exactlyOne(s.FilesystemRef != "", s.SubvolumeRef != "") {
			return fmt.Errorf("an SMB share requires smbClusterRef and one backing reference")
		}
		return nil
	case "ceph.smb.join.auth", "ceph.smb.usersgroups":
		if len(s.Secrets) == 0 {
			return fmt.Errorf("spec.secrets requires a password reference")
		}
	case "ceph.smb.cluster":
	default:
		return fmt.Errorf("spec.native.resource_type is missing or unsupported")
	}
	if s.SMBClusterRef != "" || s.FilesystemRef != "" || s.SubvolumeRef != "" {
		return fmt.Errorf("only an SMB share accepts cluster and backing references")
	}
	return nil
}

type CephNVMeoFSubsystemSpec struct {
	ClusterRef   string                `json:"clusterRef"`
	ServiceID    string                `json:"serviceID"`
	NQN          string                `json:"nqn"`
	ListenerPort *int                  `json:"listenerPort,omitempty"`
	Hosts        []string              `json:"hosts"`
	Namespaces   []CephNVMeoFNamespace `json:"namespaces"`
}

type CephNVMeoFNamespace struct {
	NSID     int64  `json:"nsid"`
	ImageRef string `json:"imageRef"`
}

func (s CephNVMeoFSubsystemSpec) validate() error {
	if slices.Contains(s.Hosts, "*") {
		return fmt.Errorf("spec.hosts cannot grant wildcard access")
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
	ClusterRef     string   `json:"clusterRef"`
	Mode           string   `json:"mode" enum:"image,pool"`
	PoolRef        string   `json:"poolRef"`
	PeerClusterRef string   `json:"peerClusterRef"`
	PeerPoolRef    string   `json:"peerPoolRef"`
	ImageRefs      []string `json:"imageRefs,omitzero"`
}

func (s CephReplicationSpec) validate() error {
	if s.ClusterRef == s.PeerClusterRef {
		return fmt.Errorf("spec.peerClusterRef must select a different cluster")
	}
	if s.Mode == "image" && len(s.ImageRefs) == 0 || s.Mode == "pool" && s.ImageRefs != nil {
		return fmt.Errorf("spec.imageRefs must be nonempty in image mode and absent in pool mode")
	}
	return nil
}
