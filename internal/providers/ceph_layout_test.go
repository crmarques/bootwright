package providers

import (
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestNativeCephRequests(t *testing.T) {
	rt := platformRuntime(t)
	d := storage{runtime: rt, cluster: "ceph-stretch"}
	rt.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec).Orchestration.PreflightPackageVersion = "5.0.3-7.el9"
	layout, err := d.layout("op-" + strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	c := layout.core
	if c["ansiblePackageVersion"] != "5.0.3-7.el9" {
		t.Fatal("lost the declared cephadm-ansible pin")
	}
	hosts := c["hosts"].([]object)
	for i, h := range hosts {
		if h["physical"] == true {
			h["hardware"] = object{"uuid": fmt.Sprintf("259218dd-3233-4a47-9232-%012d", i), "macs": []string{fmt.Sprintf("02:00:00:00:00:%02x", i)}}
			h["rootSerial"] = fmt.Sprintf("root-%d", i)
		}
	}
	if len(hosts) != 7 {
		t.Fatal("missing hosts")
	}
	var auxiliary []object
	sum := strings.Repeat("a", 64)
	for _, name := range []string{"alertmanager", "grafana", "haproxy", "keepalived", "nginx", "node_exporter", "oauth2_proxy", "prometheus"} {
		auxiliary = append(auxiliary, object{"image": "registry.example.test/" + name + "@sha256:" + sum, "name": name})
	}
	c["image"], c["registry"], c["auxiliary"] = "registry.example.test/ceph@sha256:"+sum, "registry.example.test", auxiliary
	signer := []object{{"name": "unit", "keyData": "-----BEGIN PGP PUBLIC KEY BLOCK-----\nfixture"}}
	c["packages"] = object{"licenseAccepted": true, "version": "ceph-packages-v1", "signers": object{"ceph": signer, "platform": signer}, "sources": layout.sources, "repositoryProxy": ""}
	units, err := d.units(layout, sum)
	if err != nil {
		t.Fatal(err)
	}
	gateway, err := d.gateway(layout, "rgw-default", rt.index["CephObjectGateway/rgw-default"].Spec.(*api.CephObjectGatewaySpec))
	if err != nil {
		t.Fatal(err)
	}
	if gateway.bindings["gatewayCA"].part != "ca.crt" || gateway.bindings["gatewayCA"].ref != gateway.bindings["gatewayCertificate"].ref {
		t.Fatal("gateway does not verify the bound issuer")
	}
	requests := []object{c}
	for _, unit := range append(units, gateway) {
		requests = append(requests, unit.request)
	}
	for _, host := range hosts {
		requests = append(requests, layout.hostRequest(textField(host, "name")))
	}
	for id, o := range rt.index {
		switch o.Spec.(type) {
		case *api.CephPoolSpec, *api.CephFilesystemSpec:
			u, err := d.resourceUnit(layout, o)
			if err != nil {
				t.Fatalf("%s: %v", id, err)
			}
			requests = append(requests, u.request)
		}
	}
	if len(requests) != 22 {
		t.Fatal("missing requests", len(requests))
	}
	for _, fixture := range []api.Object{
		{Metadata: api.Metadata{Name: "block"}, Spec: &api.CephRBDImageSpec{ClusterRef: d.cluster, PoolRef: "rbd", SizeBytes: 1 << 30, Features: []string{"exclusive-lock", "layering"}}},
		{Metadata: api.Metadata{Name: "volume"}, Spec: &api.CephSubvolumeSpec{ClusterRef: d.cluster, FilesystemRef: "cephfs", GroupRef: "csi", Mode: "0750"}},
		{Metadata: api.Metadata{Name: "reader"}, Spec: &api.CephClientSpec{ClusterRef: d.cluster, PoolRef: "rbd", Access: "readOnly"}},
		{Metadata: api.Metadata{Name: "writer"}, Spec: &api.CephClientSpec{ClusterRef: d.cluster, FilesystemRef: "cephfs", Access: "readWrite"}},
	} {
		unit, err := d.resourceUnit(layout, fixture)
		if err != nil {
			t.Fatal(fixture.Metadata.Name, err)
		}
		if _, ok := fixture.Spec.(*api.CephRBDImageSpec); ok {
			api.ApplyDerivedDefaults([]api.Object{fixture})
			resolved, err := d.resourceUnit(layout, fixture)
			if err != nil || !reflect.DeepEqual(resolved.request, unit.request) {
				t.Fatal("default data pool changed the native request", err)
			}
		}
		requests = append(requests, unit.request)
	}
	standard := layout
	standard.core = maps.Clone(layout.core)
	delete(standard.core, "stretch")
	var ordinaryHosts, services []object
	for _, h := range hosts {
		item := maps.Clone(h)
		item["location"] = object{}
		ordinaryHosts = append(ordinaryHosts, item)
	}
	for _, s := range c["services"].([]object) {
		item := maps.Clone(s)
		if item["service_type"] == "mon" {
			delete(item, "spec")
		}
		services = append(services, item)
	}
	standard.core["hosts"], standard.core["services"] = ordinaryHosts, services
	for _, fixture := range []api.Object{
		{Metadata: api.Metadata{Name: "ec-data"}, Spec: &api.CephPoolSpec{ClusterRef: d.cluster, Role: "rbd", Erasure: &api.CephErasure{DataChunks: 2, CodingChunks: 1}}},
		{Metadata: api.Metadata{Name: "by-host"}, Spec: &api.CephPlacementPolicySpec{ClusterRef: d.cluster}},
	} {
		u, err := d.resourceUnit(standard, fixture)
		if err != nil {
			t.Fatal(err)
		}
		requests = append(requests, u.request)
	}
	standard.delegated = maps.Clone(layout.delegated)
	standard.docs = maps.Clone(layout.docs)
	standard.core["auxiliary"] = append(slices.Clone(auxiliary), object{"name": "nvmeof", "image": "registry.example.test/nvmeof@sha256:" + sum})
	placed := []string{textField(hosts[0], "name")}
	servicesList := slices.Clone(standard.core["delegated"].([]object))
	for _, typ := range []string{"nfs", "nvmeof", "rbd-mirror"} {
		key := typ
		doc := object{"service_type": typ, "placement": object{"hosts": placed}}
		if typ != "rbd-mirror" {
			doc["service_id"] = "data"
			key += ".data"
		}
		if typ == "nvmeof" {
			doc["spec"] = object{"pool": d.poolName("rbd"), "group": "storage", "port": 5500, "enable_mtls": true}
		}
		standard.docs[key] = doc
		standard.delegated[key] = placed
		servicesList = append(servicesList, object{"name": key, "hosts": placed})
	}
	byName := func(a, b object) int { return strings.Compare(textField(a, "name"), textField(b, "name")) }
	slices.SortFunc(servicesList, byName)
	slices.SortFunc(standard.core["auxiliary"].([]object), byName)
	standard.core["delegated"] = servicesList
	export := &api.CephNFSExportSpec{ClusterRef: d.cluster, ServiceRef: "nfs.data", FilesystemRef: "cephfs", Native: object{"pseudo": "/data", "path": "/data", "transports": []any{"TCP"}, "protocols": []any{4}}}
	u, err := d.nfsExport(standard, "data", export)
	if err != nil {
		t.Fatal(err)
	}
	requests = append(requests, u.request)
	export.Native["fsal"] = object{"name": "CEPH", "fs_name": "wrong"}
	if _, err = d.nfsExport(standard, "data", export); err == nil {
		t.Fatal("unexpected filesystem")
	}
	rt.index["CephRBDImage/disk"] = api.Object{Metadata: api.Metadata{Name: "disk"}, Spec: &api.CephRBDImageSpec{ClusterRef: d.cluster, PoolRef: "rbd", SizeBytes: 1 << 30, Features: []string{"layering"}}}
	sub := &api.CephNVMeoFSubsystemSpec{ClusterRef: d.cluster, ServiceRef: "nvmeof.data", NQN: "nqn.2026-01.test.example:target", Hosts: []string{"nqn.2026-01.test.example:initiator"}, Namespaces: []api.CephNVMeoFNamespace{{NSID: 1, ImageRef: "disk"}}}
	rt.index["CephNVMeoFSubsystem/target"] = api.Object{Metadata: api.Metadata{Name: "target"}, Spec: sub}
	nv, err := d.subsystem(standard, "target", sub)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := d.nvmeService(standard, sub.ServiceRef)
	if err != nil {
		t.Fatal(err)
	}
	requests = append(requests, nv.request, svc.request)
	extra, err := d.units(standard, sum)
	if err != nil {
		t.Fatal(err)
	}
	for _, unit := range extra {
		if typ := textField(unit.request, "service.type"); typ == "nfs" || typ == "rbd-mirror" {
			requests = append(requests, unit.request)
		}
	}
	for _, name := range []string{"samba", "samba_metrics"} {
		standard.core["auxiliary"] = append(standard.core["auxiliary"].([]object), object{"name": name, "image": "registry.example.test/" + name + "@sha256:" + sum})
	}
	cluster := &api.CephSMBResourceSpec{ClusterRef: d.cluster, Native: object{"resource_type": "ceph.smb.cluster", "cluster_id": "data", "placement": object{"hosts": placed}}}
	rt.index["CephSMBResource/data"] = api.Object{Metadata: api.Metadata{Name: "data"}, Spec: cluster}
	settings := d.settings(standard)[0]
	if !slices.Equal(settings.request["settings"].(object)["modules"].([]string), []string{"nfs", "smb"}) {
		t.Fatal("missing modules")
	}
	requests = append(requests, settings.request)
	for name, v := range map[string]*api.CephSMBResourceSpec{
		"data":  cluster,
		"home":  {ClusterRef: d.cluster, FilesystemRef: "cephfs", SMBClusterRef: "data", Native: object{"resource_type": "ceph.smb.share", "cluster_id": "data", "share_id": "home", "cephfs": object{"volume": "cephfs"}}},
		"login": {ClusterRef: d.cluster, Native: object{"resource_type": "ceph.smb.join.auth", "auth_id": "login", "auth": object{"username": "test"}}, Secrets: []api.CephSMBSecret{{Path: "/auth/password", SecretRef: "login", Part: "password"}}},
		"users": {ClusterRef: d.cluster, Native: object{"resource_type": "ceph.smb.usersgroups", "users_groups_id": "users", "values": object{"users": []object{{"name": "test"}}}}, Secrets: []api.CephSMBSecret{{Path: "/values/users/0/password", SecretRef: "login", Part: "password"}}},
	} {
		u, err := d.smbUnit(standard, name, v)
		if err != nil || len(u.bindings) != len(v.Secrets) {
			t.Fatal(name, err)
		}
		requests = append(requests, u.request)
	}
	peer := standard
	peer.core = maps.Clone(standard.core)
	peer.core["fsid"] = cephFSID("other", "backup")
	peer.core["cluster"] = "backup"
	var mirrorHosts []object
	for _, h := range ordinaryHosts {
		target := maps.Clone(h)
		target["machine"] = "peer-" + textField(h, "machine")
		mirrorHosts = append(mirrorHosts, target)
	}
	peer.core["hosts"] = mirrorHosts
	spec := &api.CephReplicationSpec{ClusterRef: d.cluster, PeerClusterRef: "backup"}
	rel := api.Object{Metadata: api.Metadata{Name: "mirror"}, Spec: spec}
	rt.index["CephReplication/mirror"] = rel
	peerHost := storage{runtime: rt, cluster: spec.PeerClusterRef}
	if d.ExclusiveResource() != peerHost.ExclusiveResource() {
		t.Fatal("unlocked mirror")
	}
	mirror := replication{cephInstall{storage: d, resource: &rel}, spec}
	rt.index["CephPool/backup"] = api.Object{Metadata: api.Metadata{Name: "backup"}, Spec: &api.CephPoolSpec{ClusterRef: "backup", NativeName: d.poolName("rbd"), Role: "rbd"}}
	pair := api.CephPoolPair{PoolRef: "rbd", PeerPoolRef: "backup", Mode: "image", ImageRefs: []string{"disk"}}
	if _, err = mirror.pairRequest(standard, peer, pair); err == nil {
		t.Fatal("non journaled replication")
	}
	api.ApplyDerivedDefaults([]api.Object{rt.index["CephRBDImage/disk"]})
	rt.index["CephRBDImage/disk"].Spec.(*api.CephRBDImageSpec).Features = []string{"layering", "exclusive-lock", "journaling"}
	req, err := mirror.pairRequest(standard, peer, pair)
	if err != nil {
		t.Fatal(err)
	}
	requests = append(requests, req)
	pair.ImageRefs = nil
	pair.Mode = "pool"
	req, err = mirror.pairRequest(standard, peer, pair)
	if err != nil || len(req["images"].([]object)) != 1 {
		t.Fatal(err)
	}
	requests = append(requests, req)
	user := api.Object{Metadata: api.Metadata{Name: "uploader"}, Spec: &api.CephObjectUserSpec{ClusterRef: d.cluster, ObjectGatewayRef: "rgw-default", AccessKeyRef: "upload-key"}}
	rt.index["CephObjectUser/uploader"] = user
	u, err = d.resourceUnit(layout, user)
	if err != nil || u.output != "" || u.bindings["objectAccessKey"].part != "username" || u.bindings["objectSecretKey"].part != "password" || textField(u.request, "objectUser.displayName") != "uploader" {
		t.Fatal("user", err)
	}
	bucket := api.Object{Metadata: api.Metadata{Name: "uploads"}, Spec: &api.CephObjectBucketSpec{ClusterRef: d.cluster, ObjectGatewayRef: "rgw-default", OwnerRef: "uploader", Policy: object{"Version": "2012-10-17", "Statement": []any{object{"Effect": "Deny", "Principal": "*", "Action": "s3:DeleteObject", "Resource": "arn:aws:s3:::uploads/*"}}}}}
	b, err := d.resourceUnit(layout, bucket)
	if err != nil || fmt.Sprint(pathValue(b.request, "objectBucket.port")) != "443" || b.bindings["gatewayCA"].part != "ca.crt" || len(b.bindings) != 2 || b.bindings["gatewayCertificate"].part != "tls.crt" {
		t.Fatal("bucket", err)
	}
	requests = append(requests, u.request, b.request)
	if len(requests) != 42 {
		t.Fatalf("expected 42 native requests, got %d", len(requests))
	}
	data, err := json.Marshal(requests)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "python3", "-B", "-c", `
import sys,json
sys.path.insert(0,"../../ansible/collections")
from ansible_collections.bootwright.core.plugins.module_utils import ceph_native,ceph_core
for req in json.load(sys.stdin):
    if req["version"]=="ceph-host-v1":
        ceph_core.host_request(req)
    elif req["version"]=="ceph-smb-v1":
        ceph_core.smb_request(req)
    elif req["version"]=="ceph-replication-v1":
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_replication_native as replication
        replication.validate(req)
        worker=object.__new__(replication.ReplicationWorker)
        worker.replication=req
        worker.endpoint=req["primary"]
        first=worker.mark("attempt")
        worker.endpoint["pool"]["name"]="other"
        assert first != worker.mark("attempt")
    else:
        ceph_native.validate(req)
        for member in ("objectUser","objectBucket"):
            if member in req:
                req[member]["previous"]={"id":"native","config":"e"*64}
                ceph_native.validate(req)
                req[member]["previous"]["config"]="wrong"
                try:
                    ceph_native.validate(req)
                except ceph_native.Refusal:
                    pass
                else:
                    raise AssertionError("invalid prior state accepted")
`)
	cmd.Stdin = strings.NewReader(string(data))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native request: %v\n%s", err, out)
	}
}

func TestCephPlatformSource(t *testing.T) {
	// Proves: CEPH-93
	rt := platformRuntime(t)
	d := storage{runtime: rt, cluster: "ceph-stretch"}
	owner := "op-" + strings.Repeat("a", 32)
	layout, err := d.layout(owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range layout.sources {
		if source["subscription"] == nil || source["repositories"] != nil || textField(source, "certificateRef") == "" {
			t.Fatal("a Satellite profile lost its Satellite source", source)
		}
		subscription, _ := source["subscription"].(object)
		if len(source) != 4 || len(subscription) != 2 || textField(source, "profile") == "" || textField(subscription, "hostname") == "" || textField(subscription, "contentBaseURL") == "" {
			t.Fatal("a Satellite source changed its recorded shape, which an installed cluster's pin covers", source)
		}
	}
	profile := rt.index["MachineInstallProfile/rhel-ceph-node"].Spec.(*api.MachineInstallProfileSpec)
	profile.Subscription = nil
	if _, err := d.layout(owner); err == nil {
		t.Fatal("built a request for a host with no platform source")
	}
	profile.Customizations.Repositories = &api.OSRepositories{Configure: []api.OSRepository{
		{ID: "baseos", BaseURL: "https://tree.outsider.test/rhel9/BaseOS"},
		{ID: "appstream", BaseURL: "https://tree.outsider.test/rhel9/AppStream"},
	}}
	layout, err = d.layout(owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range layout.sources {
		repositories, _ := source["repositories"].(object)
		baseos, _ := repositories["baseos"].(object)
		if source["subscription"] != nil || source["certificateRef"] != nil || baseos["url"] != "https://tree.outsider.test/rhel9/BaseOS" || baseos["proxied"] != false {
			t.Fatal("a configured profile lost its repositories", source)
		}
	}
	rt.index["CephCluster/ceph-stretch"].Spec.(*api.CephClusterSpec).Networking.EgressProfileRef = "platform"
	layout, err = d.layout(owner)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(layout.sources, platformProxied) {
		t.Fatal("a repository outside the bypass list was not marked proxied")
	}
	profileEgress := rt.index["EgressProfile/platform"].Spec.(*api.EgressProfileSpec)
	profileEgress.NoProxy = append(profileEgress.NoProxy, "tree.outsider.test")
	layout, err = d.layout(owner)
	if err != nil || slices.ContainsFunc(layout.sources, platformProxied) {
		t.Fatal("a bypassed repository was marked proxied", err)
	}
}

func TestCephEgress(t *testing.T) {
	rt := platformRuntime(t)
	base := object{"callHome": "enabled", "packageRepository": "https://repo.example.test/packages"}
	packs := object{}
	if err := rt.cephRoutes(base, packs, "platform", map[string][]byte{}); err != nil || packs["repositoryProxy"] != "" || base["callHomeProxy"] == nil {
		t.Fatal("incorrect package or call home route", err)
	}
	for host, direct := range map[string]bool{"192.0.2.12": true, "192.0.3.12": false, "mirror.example.test:5050": true, "outsider.test": false, "badexample.test": false} {
		p, err := rt.imageProxy("platform", "https://"+host+"/path")
		if err != nil || (p == "") != direct {
			t.Fatal(host, err)
		}
	}
	rt.index["Proxy/default"] = api.Object{Spec: &api.ProxySpec{External: &api.ExternalProxy{HTTPSProxy: "http://proxy.example.test", CredentialsRef: "secret"}}}
	if _, err := rt.imageProxy("platform", "https://outsider.test"); err == nil {
		t.Fatal("unsupported credentials bypassed proxy")
	}
}

func TestCephPackageProxy(t *testing.T) {
	rt := platformRuntime(t)
	profile := rt.index["EgressProfile/platform"].Spec.(*api.EgressProfileSpec)
	ext := &api.ExternalProxy{HTTPSProxy: "https://proxy.example.test:443", CredentialsRef: "account", TLS: &api.ClientTLS{TrustBundleRef: "authority"}}
	rt.index["Proxy/"+profile.ProxyRef] = api.Object{Spec: &api.ProxySpec{External: ext}}
	rt.read = func(ref, _ string) (map[string][]byte, map[string][]byte, error) {
		switch ref {
		case "authority":
			return map[string][]byte{"ca.crt": []byte("private-anchor-fixture")}, nil, nil
		case "account":
			return map[string][]byte{"username": []byte("fixture"), "password": []byte("pw")}, nil, nil
		default:
			t.Fatal("unexpected reference")
			return nil, nil, missingSource
		}
	}
	packs, private := object{}, map[string][]byte{}
	if err := rt.packageProxy("platform", "https://outsider.test/packages", packs, private); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(packs)
	for k, v := range map[string]string{"packageProxyAuth": "Zml4dHVyZTpwdw==", "packageProxyCA": "private-anchor-fixture"} {
		if string(private[k]) != v || strings.Contains(string(body), v) {
			t.Fatal("incorrect material boundary", k)
		}
	}
	if packs["repositoryProxy"] != ext.HTTPSProxy || packs["repositoryProxyCredentialsRef"] != "account" || packs["repositoryProxyTrustBundleRef"] != "authority" {
		t.Fatal("missing proxy pins")
	}
	profile.NoProxy = []string{"local.test"}
	rt.read = nil
	if err := rt.packageProxy("platform", "https://local.test/packages", object{}, nil); err != nil {
		t.Fatal(err)
	}
	ext.HTTPSProxy = "http://proxy.example.test:3128"
	if err := rt.packageProxy("platform", "https://outsider.test/packages", object{}, nil); err == nil {
		t.Fatal("cleartext authorization")
	}
}
