package v1alpha1

import (
	"cmp"
	"fmt"
	"slices"
)

func (g *cephValidation) pool(cluster, ref, role string, replicated bool) bool {
	p, ok := lookup[CephPoolSpec](g.index, CephPool, ref)
	return ok && p.ClusterRef == cluster && p.Role == role && (!replicated || p.Erasure == nil)
}

func (g *cephValidation) resource(o Object, c *cephInventory, cluster string) error {
	name := o.Metadata.Name
	if c.spec.Topology.Stretch != nil {
		switch o.Kind {
		case CephPlacementPolicy, CephSMBResource, CephNFSExport, CephNVMeoFSubsystem:
			return fmt.Errorf("resource is unsupported in stretch mode")
		}
	}
	switch s := o.Spec.(type) {
	case *CephPoolSpec:
		if !g.claim(cluster, "pool", cmp.Or(s.NativeName, name), "") {
			return fmt.Errorf("duplicate native pool name")
		}
		r := s.Replicated
		single := c.spec.Topology.SingleHostDefaults
		if single && (s.PlacementPolicyRef != "" || s.Erasure != nil) {
			return fmt.Errorf("single-host Ceph admits only replicated pools without a placement policy")
		}
		if c.spec.Topology.Stretch != nil && (s.PlacementPolicyRef != "" || r != nil || s.Erasure != nil) {
			return fmt.Errorf("stretch pools inherit cluster protection")
		}
		if s.PlacementPolicyRef != "" {
			policy, ok := lookup[CephPlacementPolicySpec](g.index, CephPlacementPolicy, s.PlacementPolicyRef)
			if !ok || policy.ClusterRef != cluster {
				return fmt.Errorf("spec.placementPolicyRef requires a policy of this cluster")
			}
			r = policy.Replicated
		}
		if e := s.Erasure; e != nil {
			if e.DataChunks > c.osdHosts-e.CodingChunks {
				return fmt.Errorf("insufficient OSD hosts for erasure coding")
			}
			return nil
		}
		size, capacity := 3, c.osdHosts
		if c.spec.Topology.Stretch != nil {
			size = 4
		}
		if single {
			size, capacity = 2, c.osdDisks
		}
		if r != nil && r.Size != nil {
			size = *r.Size
		}
		if size > capacity || r != nil && r.MinSize != nil && *r.MinSize > size {
			return fmt.Errorf("effective replica count is below minSize or exceeds OSD hosts")
		}
	case *CephFilesystemSpec:
		key := "mds." + name
		svc := c.services[key]
		if svc.kind != "mds" || !s.fitsMDS(svc, c.placements[key]) {
			return fmt.Errorf("missing matching MDS service or insufficient MDS placement")
		}
		if !g.pool(cluster, s.MetadataPoolRef, "cephfsMetadata", true) || !g.claim(cluster, "attachment", s.MetadataPoolRef, "") {
			return fmt.Errorf("spec.metadataPoolRef requires a dedicated replicated metadata pool")
		}
		pools := append([]string{s.DefaultDataPoolRef}, s.AdditionalDataPoolRefs...)
		for i, ref := range pools {
			if !g.pool(cluster, ref, "cephfsData", i == 0) || !g.claim(cluster, "attachment", ref, "") {
				return fmt.Errorf("invalid or shared filesystem data pool")
			}
		}
	case *CephSubvolumeSpec:
		fs, ok := lookup[CephFilesystemSpec](g.index, CephFilesystem, s.FilesystemRef)
		if !ok || fs.ClusterRef != cluster {
			return fmt.Errorf("spec.filesystemRef requires a filesystem of this cluster")
		}
		if s.GroupRef != "" && !slices.ContainsFunc(fs.SubvolumeGroups, func(group CephSubvolumeGroup) bool { return group.Name == s.GroupRef }) {
			return fmt.Errorf("spec.groupRef is absent from the selected filesystem")
		}
		if s.PoolLayoutRef != "" && !fs.hasDataPool(s.PoolLayoutRef) {
			return fmt.Errorf("spec.poolLayoutRef is not attached to the selected filesystem")
		}
	case *CephRBDImageSpec:
		if !g.pool(cluster, s.PoolRef, "rbd", true) || s.DataPoolRef != "" && !g.pool(cluster, s.DataPoolRef, "rbd", false) {
			return fmt.Errorf("invalid RBD pool reference")
		}
	case *CephClientSpec:
		if s.PoolRef != "" {
			if !g.pool(cluster, s.PoolRef, "rbd", true) {
				return fmt.Errorf("spec.poolRef requires a replicated RBD pool")
			}
		} else if _, err := g.filesystem(cluster, s.FilesystemRef, s.SubvolumeRef, ""); err != nil {
			return err
		}
	case *CephObjectGatewaySpec:
		return g.gateway(c, name, s)
	case *CephObjectUserSpec:
		gw, ok := lookup[CephObjectGatewaySpec](g.index, CephObjectGateway, s.ObjectGatewayRef)
		if !ok || gw.ClusterRef != cluster || name == "dashboard" || !g.secret(s.AccessKeyRef, "usernamePassword") {
			return fmt.Errorf("invalid object user name, gateway or access key")
		}
	case *CephObjectBucketSpec:
		if len(name) < 3 {
			return fmt.Errorf("metadata.name must contain at least 3 characters for an S3 bucket")
		}
		user, ok := lookup[CephObjectUserSpec](g.index, CephObjectUser, s.OwnerRef)
		if !ok || user.ClusterRef != cluster || user.ObjectGatewayRef != s.ObjectGatewayRef {
			return fmt.Errorf("spec.ownerRef must resolve in the selected gateway")
		}
		gw, ok := lookup[CephObjectGatewaySpec](g.index, CephObjectGateway, s.ObjectGatewayRef)
		if !ok || gw.ClusterRef != cluster || !c.tls(gw.ServiceRef) {
			return fmt.Errorf("spec.objectGatewayRef requires a gateway with verified TLS")
		}
	case *CephNFSExportSpec:
		if c.services[s.ServiceRef].kind != "nfs" {
			return fmt.Errorf("spec.serviceRef requires an NFS service")
		}
		pseudo, _ := s.Native["pseudo"].(string)
		if !g.claim(cluster, "export", s.ServiceRef, pseudo) {
			return fmt.Errorf("duplicate NFS pseudo path")
		}
		fs, err := g.filesystem(cluster, s.FilesystemRef, s.SubvolumeRef, "nfs")
		if err != nil {
			return err
		}
		fsal, _ := s.Native["fsal"].(map[string]any)
		if v, ok := fsal["fs_name"]; ok && v != fs {
			return fmt.Errorf("spec.native.fsal.fs_name contradicts the selected filesystem")
		}
	case *CephSMBResourceSpec:
		if _, err := s.sources(g.index); err != nil {
			return err
		}
		key, err := s.nativeKey()
		if err != nil {
			return err
		}
		if !g.claim(cluster, key[0], key[1], key[2]) {
			return fmt.Errorf("duplicate SMB resource identity")
		}
		for i, b := range s.Secrets {
			if !g.password(b.SecretRef, b.Part, false) {
				return fmt.Errorf("spec.secrets[%d] requires a password or declared opaque part", i)
			}
		}
		if key[0] == "ceph.smb.share" {
			smb, ok := lookup[CephSMBResourceSpec](g.index, CephSMBResource, s.SMBClusterRef)
			if !ok || smb.ClusterRef != cluster || smb.Native["resource_type"] != "ceph.smb.cluster" || smb.Native["cluster_id"] != key[1] {
				return fmt.Errorf("spec.smbClusterRef contradicts native.cluster_id")
			}
			fs, err := g.filesystem(cluster, s.FilesystemRef, s.SubvolumeRef, "smb")
			if err != nil {
				return err
			}
			backing, _ := s.Native["cephfs"].(map[string]any)
			if backing["volume"] != fs {
				return fmt.Errorf("spec.native.cephfs.volume must name the selected filesystem")
			}
			if v, ok := backing["subvolume"]; ok && v != s.SubvolumeRef {
				return fmt.Errorf("spec.native.cephfs.subvolume contradicts subvolumeRef")
			}
		}
	case *CephNVMeoFSubsystemSpec:
		if c.services[s.ServiceRef].kind != "nvmeof" || !g.claim(cluster, "subsystem", s.NQN, "") {
			return fmt.Errorf("unknown NVMe-oF service or duplicate NQN")
		}
		for i, ns := range s.Namespaces {
			image, ok := lookup[CephRBDImageSpec](g.index, CephRBDImage, ns.ImageRef)
			if !ok || image.ClusterRef != cluster || !g.claim(cluster, "namespace", ns.ImageRef, "") {
				return fmt.Errorf("spec.namespaces[%d] requires a dedicated image of this cluster", i)
			}
		}
	case *CephReplicationSpec:
		return g.replication(s)
	}
	return nil
}

// Resolve a filesystem or subvolume scope before interpreting vendor paths.
// The live subvolume path is still needed before serving the export.
func (g *cephValidation) filesystem(cluster, fs, subvolume, protocol string) (string, error) {
	if subvolume != "" {
		sub, ok := lookup[CephSubvolumeSpec](g.index, CephSubvolume, subvolume)
		if !ok || sub.ClusterRef != cluster {
			return "", fmt.Errorf("spec.subvolumeRef requires a subvolume of this cluster")
		}
		fs = sub.FilesystemRef
	}
	filesystem, ok := lookup[CephFilesystemSpec](g.index, CephFilesystem, fs)
	if !ok || filesystem.ClusterRef != cluster {
		return "", fmt.Errorf("missing backing filesystem of this cluster")
	}
	if protocol != "" {
		if g.claimed[[4]string{cluster, "nfs", fs, subvolume}] && protocol == "smb" || g.claimed[[4]string{cluster, "smb", fs, subvolume}] && protocol == "nfs" {
			return "", fmt.Errorf("NFS and SMB cannot serve the same backing")
		}
		g.claim(cluster, protocol, fs, subvolume)
	}
	return fs, nil
}

func (g *cephValidation) gateway(c *cephInventory, name string, s *CephObjectGatewaySpec) error {
	cluster := s.ClusterRef
	if c.services[s.ServiceRef].kind != "rgw" || !g.claim(cluster, "gateway service", s.ServiceRef, "") {
		return fmt.Errorf("spec.serviceRef must select a unique RGW service")
	}
	if !g.claim(cluster, "realm", s.Realm, "") || !g.claim(cluster, "zone group", s.ZoneGroup, "") || !g.claim(cluster, "zone", s.Zone, "") {
		return fmt.Errorf("duplicate realm, zone group or zone")
	}
	fqdn := s.EndpointName(name, g.clustersDomain)
	if !g.claim("", "endpoint", fqdn, "") {
		return fmt.Errorf("duplicate gateway endpoint")
	}
	if p := s.Pools; p != nil {
		for i, ref := range []string{p.IndexPoolRef, p.DataPoolRef, p.DataExtraPoolRef} {
			if ref != "" && (!g.pool(cluster, ref, "rgw", i != 1) || !g.claim(cluster, "attachment", ref, "")) {
				return fmt.Errorf("invalid or shared gateway pool")
			}
		}
	}
	if a := s.Authentication; a != nil {
		if !c.tls(s.ServiceRef) {
			return fmt.Errorf("spec.authentication requires TLS at the terminating service")
		}
		if a.STS != nil && !g.secret(a.STS.KeyRef, "token") {
			return fmt.Errorf("spec.authentication.sts.keyRef requires a token Secret")
		}
		if a.LDAP != nil {
			if !g.secret(a.LDAP.BindPasswordRef, "token") {
				return fmt.Errorf("spec.authentication.ldap.bindPasswordRef requires a token Secret")
			}
			if _, ok := lookup[LDAPServerSpec](g.index, LDAPServer, a.LDAP.ServerRef); !ok {
				return fmt.Errorf("spec.authentication.ldap requires an LDAP server")
			}
		}
	}
	return nil
}

func (c *cephInventory) tls(key string) bool {
	terminator := key
	for name, svc := range c.services {
		if svc.kind == "ingress" && svc.backend == key && svc.config["keepalive_only"] != true {
			if terminator != key {
				return false
			}
			terminator = name
		}
	}
	return c.services[terminator].config["ssl"] == true && slices.ContainsFunc(c.spec.Orchestration.ServiceSecrets, func(b CephServiceSecret) bool {
		return b.ServiceRef == terminator && b.Path == "/spec/ssl_cert"
	})
}

func (g *cephValidation) replication(s *CephReplicationSpec) error {
	peer := g.clusters[s.PeerClusterRef]
	if peer == nil || peer.services["rbd-mirror"].kind != "rbd-mirror" {
		return fmt.Errorf("spec.peerClusterRef requires a cluster with rbd-mirror")
	}
	if !g.claim(s.ClusterRef, "replication", "", "") || !g.claim(s.PeerClusterRef, "replication", "", "") {
		return fmt.Errorf("a cluster belongs to multiple replication relationships")
	}
	for i, p := range s.PoolPairs {
		source, ok := lookup[CephPoolSpec](g.index, CephPool, p.PoolRef)
		target, found := lookup[CephPoolSpec](g.index, CephPool, p.PeerPoolRef)
		if !ok || !found || !g.pool(s.ClusterRef, p.PoolRef, "rbd", true) || !g.pool(s.PeerClusterRef, p.PeerPoolRef, "rbd", true) || cmp.Or(source.NativeName, p.PoolRef) != cmp.Or(target.NativeName, p.PeerPoolRef) {
			return fmt.Errorf("spec.poolPairs[%d] requires replicated RBD pools with equal native names", i)
		}
		for _, ref := range p.ImageRefs {
			image, ok := lookup[CephRBDImageSpec](g.index, CephRBDImage, ref)
			if !ok || image.ClusterRef != s.ClusterRef || image.PoolRef != p.PoolRef || image.SeparateDataPool() != "" || !slices.Contains(image.Features, "journaling") {
				return fmt.Errorf("spec.poolPairs[%d].imageRefs requires journaled primary images without a data pool", i)
			}
		}
	}
	return nil
}

// Resolve vendor references within one FSID. Native IDs and blueprint
// object names are independent, including on another Ceph cluster.
func (s *CephSMBResourceSpec) sources(index map[string]Object) ([]string, error) {
	if s.Native["resource_type"] != "ceph.smb.cluster" {
		return nil, nil
	}
	var result []string
	domain, _ := s.Native["domain_settings"].(map[string]any)
	for _, group := range []struct {
		key, kind, field string
		list             any
	}{
		{"join_sources", "ceph.smb.join.auth", "auth_id", domain["join_sources"]},
		{"user_group_settings", "ceph.smb.usersgroups", "users_groups_id", s.Native["user_group_settings"]},
	} {
		if group.list == nil {
			continue
		}
		sources, ok := group.list.([]any)
		if !ok || len(sources) == 0 {
			return nil, fmt.Errorf("spec.native %s must be a nonempty list", group.key)
		}
		for _, source := range sources {
			entry, _ := source.(map[string]any)
			ref, _ := entry["ref"].(string)
			if ref == "" || entry["source_type"] != nil && entry["source_type"] != "resource" {
				return nil, fmt.Errorf("spec.native %s requires a resource ref", group.key)
			}
			found := ""
			for _, o := range index {
				other, ok := o.Spec.(*CephSMBResourceSpec)
				if !ok || other.ClusterRef != s.ClusterRef || other.Native["resource_type"] != group.kind || other.Native[group.field] != ref {
					continue
				}
				if found != "" {
					return nil, fmt.Errorf("ambiguous SMB resource reference")
				}
				found = o.Metadata.Name
			}
			if found == "" || slices.Contains(result, found) {
				return nil, fmt.Errorf("spec.native %s has an unknown or repeated ref", group.key)
			}
			result = append(result, found)
		}
	}
	return result, nil
}
