package v1alpha1

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

var cephMemberKinds = []Kind{
	CephPlacementPolicy, CephPool, CephRBDImage, CephClient, CephFilesystem, CephSubvolume,
	CephObjectGateway, CephObjectUser, CephObjectBucket, CephNFSExport, CephSMBResource,
	CephNVMeoFSubsystem, CephReplication,
}

// Proves: CEPH-RESOURCES-1
func TestCephMemberMembership(t *testing.T) {
	var got []Kind
	for _, kind := range Kinds() {
		if _, ok := reflect.New(documents[kind].spec).Interface().(CephMember); ok {
			got = append(got, kind)
		}
	}
	if want := slices.Sorted(slices.Values(cephMemberKinds)); !slices.Equal(got, want) {
		t.Fatalf("CephMember kinds = %v, want %v", got, want)
	}
	if _, ok := reflect.New(documents[CephCluster].spec).Interface().(CephMember); ok {
		t.Fatal("CephCluster has no cluster reference and must not be a member")
	}
}

func TestEveryCephKindIsClassified(t *testing.T) {
	for _, kind := range Kinds() {
		if strings.HasPrefix(string(kind), "Ceph") != IsCephKind(kind) {
			t.Errorf("%s: IsCephKind = %v; a Ceph kind must be CephCluster or implement CephMember", kind, IsCephKind(kind))
		}
	}
}

func TestCephClusterRefReadsTheClusterRefField(t *testing.T) {
	for _, kind := range cephMemberKinds {
		spec := reflect.New(documents[kind].spec)
		spec.Elem().FieldByName("ClusterRef").SetString("east")
		if got := spec.Interface().(CephMember).CephClusterRef(); got != "east" {
			t.Errorf("%s: CephClusterRef = %q", kind, got)
		}
	}
}

func TestIsCephObject(t *testing.T) {
	for id, want := range map[string]bool{
		"CephCluster/east": true, "CephPool/data": true, "CephReplication/pair": true,
		"Secret/CephPool": false, "Machine/ceph-1": false, "Cephalopod/x": false, "CephPool": false, "": false,
	} {
		if got := IsCephObject(id); got != want {
			t.Errorf("IsCephObject(%q) = %v, want %v", id, got, want)
		}
	}
}
