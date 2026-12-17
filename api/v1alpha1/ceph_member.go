package v1alpha1

import (
	"reflect"
	"strings"
	"sync"
)

// CephMember is implemented by every Ceph spec that belongs to a CephCluster.
// CephCluster itself is not a member.
type CephMember interface {
	CephClusterRef() string
}

func (s CephPlacementPolicySpec) CephClusterRef() string { return s.ClusterRef }
func (s CephPoolSpec) CephClusterRef() string            { return s.ClusterRef }
func (s CephFilesystemSpec) CephClusterRef() string      { return s.ClusterRef }
func (s CephSubvolumeSpec) CephClusterRef() string       { return s.ClusterRef }
func (s CephRBDImageSpec) CephClusterRef() string        { return s.ClusterRef }
func (s CephClientSpec) CephClusterRef() string          { return s.ClusterRef }
func (s CephObjectGatewaySpec) CephClusterRef() string   { return s.ClusterRef }
func (s CephObjectUserSpec) CephClusterRef() string      { return s.ClusterRef }
func (s CephObjectBucketSpec) CephClusterRef() string    { return s.ClusterRef }
func (s CephNFSExportSpec) CephClusterRef() string       { return s.ClusterRef }
func (s CephSMBResourceSpec) CephClusterRef() string     { return s.ClusterRef }
func (s CephNVMeoFSubsystemSpec) CephClusterRef() string { return s.ClusterRef }
func (s CephReplicationSpec) CephClusterRef() string     { return s.ClusterRef }

var cephKinds = sync.OnceValue(func() map[Kind]bool {
	member := reflect.TypeFor[CephMember]()
	kinds := map[Kind]bool{CephCluster: true}
	for kind, doc := range documents {
		if reflect.PointerTo(doc.spec).Implements(member) {
			kinds[kind] = true
		}
	}
	return kinds
})

// IsCephKind reports whether kind is CephCluster or a CephMember kind.
func IsCephKind(kind Kind) bool { return cephKinds()[kind] }

// IsCephObject reports whether an object identity such as "CephPool/data"
// names a Ceph kind. It reads the kind from the identity, never from the
// current blueprint.
func IsCephObject(identity string) bool {
	kind, _, ok := strings.Cut(identity, "/")
	return ok && IsCephKind(Kind(kind))
}
