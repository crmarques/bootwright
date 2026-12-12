package v1alpha1

import "testing"

func TestCephPoolAutoscale(t *testing.T) {
	const doc = `apiVersion: bootwright.io/v1alpha1
kind: CephPool
metadata: {name: data}
spec:
  clusterRef: storage
  role: rbd
  autoscale: {bulk: false, targetSizeRatio: 0.25, pgNumMin: 0}
`
	objects, err := Decode([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	a := objects[0].Spec.(*CephPoolSpec).Autoscale
	if a == nil || a.Bulk == nil || *a.Bulk || a.TargetSizeRatio == nil || *a.TargetSizeRatio != 0.25 || a.PGNumMin == nil || *a.PGNumMin != 0 {
		t.Fatal("autoscaling settings lost explicit values")
	}
}

func TestCephConstraints(t *testing.T) {
	for _, tc := range []struct {
		kind Kind
		spec string
	}{
		{CephPool, "{clusterRef: c, role: rbd, replicated: {}, erasure: {dataChunks: 2, codingChunks: 1}}"},
		{CephClient, "{clusterRef: c, access: readOnly, poolRef: a, filesystemRef: b}"},
		{CephSMBResource, "{clusterRef: c, native: {resource_type: ceph.smb.cluster, intent: removed}}"},
		{CephSMBResource, "{clusterRef: c, native: {resource_type: ceph.smb.cluster, users: [{password: inline}]}}"},
		{CephNVMeoFSubsystem, "{clusterRef: c, serviceID: gw, nqn: test, hosts: ['*'], namespaces: []}"},
		{CephNVMeoFSubsystem, "{clusterRef: c, serviceID: gw, nqn: test, hosts: [], namespaces: [{nsid: 4294967295, imageRef: vol}]}"},
		{CephReplication, "{clusterRef: c, peerClusterRef: c, mode: pool, poolRef: a, peerPoolRef: b}"},
		{CephReplication, "{clusterRef: c, peerClusterRef: d, mode: image, poolRef: a, peerPoolRef: b, imageRefs: []}"},
	} {
		doc := "apiVersion: bootwright.io/v1alpha1\nkind: " + string(tc.kind) + "\nmetadata: {name: test}\nspec: " + tc.spec
		if _, err := Decode([]byte(doc)); err == nil {
			t.Errorf("accepted invalid %s %s", tc.kind, tc.spec)
		}
	}
}
