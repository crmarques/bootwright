package v1alpha1

import (
	"strings"
	"testing"
)

func TestCephPoolAutoscale(t *testing.T) {
	const doc = `apiVersion: bootwright.io/v1alpha1
kind: CephPool
metadata:
  name: data

spec:
  clusterRef: storage
  role: rbd

  autoscale:
    bulk: false
    targetSizeRatio: 0.25
    pgNumMin: 0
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
		{CephPool, `
clusterRef: c
role: rbd
replicated: {}

erasure:
  dataChunks: 2
  codingChunks: 1
`},
		{CephClient, `
clusterRef: c
access: readOnly
poolRef: a
filesystemRef: b
`},
		{CephSMBResource, `
clusterRef: c

native:
  resource_type: ceph.smb.cluster
  cluster_id: test
  intent: removed
`},
		{CephSMBResource, `
clusterRef: c

native:
  resource_type: ceph.smb.cluster
  cluster_id: test

  users:
    - password: inline
`},
		{CephNVMeoFSubsystem, `
clusterRef: c
serviceRef: nvmeof.gw
nqn: test

hosts:
  - '*'

namespaces:
  - nsid: 1
    imageRef: vol
`},
		{CephNVMeoFSubsystem, `
clusterRef: c
serviceRef: nvmeof.gw
nqn: test

hosts:
  - host

namespaces:
  - nsid: 4294967295
    imageRef: vol
`},
		{CephReplication, `
clusterRef: c
peerClusterRef: c

poolPairs:
  - poolRef: a
    peerPoolRef: b
    mode: pool
`},
		{CephReplication, `
clusterRef: c
peerClusterRef: d

poolPairs:
  - poolRef: a
    peerPoolRef: b
    mode: image
`},
	} {
		if _, err := Decode(wire(tc.kind, tc.spec)); err == nil {
			t.Errorf("accepted invalid %s %s", tc.kind, tc.spec)
		}
	}
}

func TestCephServiceIdentity(t *testing.T) {
	doc := string(readFixture(t, "../../examples/cloud-platform/input-files/clusters/ceph-stretch/cluster.yaml"))
	if _, err := Decode([]byte(doc)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to string }{
		{"service_id: default", "service_id: renamed"},
		{"service_type: grafana", "service_type: prometheus"},
		{"service_id: default", "service_id: default\n      service_name: rgw.other"},
		{"rgw_frontend_port: 8080", "rgw_zone: other"},
		{"backend_service: rgw.default", "backend_service: ingress.rgw.default"},
		{"serviceRef: mgmt-gateway", "serviceRef: rgw.missing"},
		{"path: /spec/ssl_key", "path: /spec/backend_service"},
		{"path: /spec/ssl_key", "path: /spec/ssl_cert"},
		{"part: tls.key", "part: tls.crt"},
	} {
		if _, err := Decode([]byte(strings.Replace(doc, tc.from, tc.to, 1))); err == nil {
			t.Errorf("accepted %s", tc.to)
		}
	}
}

func TestCephResourceFields(t *testing.T) {
	for _, tc := range []struct {
		kind           Kind
		spec, from, to string
	}{
		{CephPool, `clusterRef: c
role: rbd
placementPolicyRef: replica`, "role: rbd", "role: rbd\nreplicated: {}"},
		{CephFilesystem, `clusterRef: c
metadataPoolRef: meta
defaultDataPoolRef: data

additionalDataPoolRefs:
  - cold`, "- cold", "- data"},
		{CephSubvolume, `clusterRef: c
filesystemRef: fs
groupRef: team
sizeBytes: 1`, "sizeBytes: 1", "sizeBytes: 0"},
		{CephRBDImage, `clusterRef: c
poolRef: images
sizeBytes: 1`, "sizeBytes: 1", "sizeBytes: -1"},
		{CephObjectGateway, `clusterRef: c
serviceRef: rgw.default
realm: eu
zoneGroup: eu
zone: west`, "rgw.default", "nfs.default"},
		{CephObjectUser, `clusterRef: c
objectGatewayRef: gw
accessKeyRef: s3`, "accessKeyRef", "keyRef"},
		{CephNFSExport, `clusterRef: c
serviceRef: nfs.export
filesystemRef: fs

native:
  pseudo: /team
  path: /team

  protocols:
    - 4

  transports:
    - TCP`, "- TCP", "- UDP"},
		{CephSMBResource, `clusterRef: c

native:
  resource_type: ceph.smb.join.auth
  auth_id: join

  auth:
    username: joiner

secrets:
  - path: /auth/password
    secretRef: join
    part: password`, "/auth/password", "/auth/username"},
		{CephSMBResource, `clusterRef: c

native:
  resource_type: ceph.smb.usersgroups
  users_groups_id: team

  values:
    users:
      - name: user

secrets:
  - path: /values/users/0/password
    secretRef: account
    part: password`, "/0/", "/1/"},
		{CephNVMeoFSubsystem, `clusterRef: c
serviceRef: nvmeof.gw
nqn: nqn.2026-01.test.example:storage

hosts:
  - nqn.2026-01.test.example:host

namespaces:
  - nsid: 2
    imageRef: a

  - nsid: 1
    imageRef: b`, "nsid: 1", "nsid: 2"},
		{CephReplication, `clusterRef: c
peerClusterRef: d

poolPairs:
  - poolRef: primary
    peerPoolRef: secondary
    mode: pool

  - poolRef: small
    peerPoolRef: copy
    mode: image
    imageRefs:
      - root`, "poolRef: small", "poolRef: primary"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			if _, err := Decode(wire(tc.kind, tc.spec)); err != nil {
				t.Fatal(err)
			}
			if _, err := Decode(wire(tc.kind, strings.Replace(tc.spec, tc.from, tc.to, 1))); err == nil {
				t.Errorf("accepted %s", tc.to)
			}
		})
	}
}
