package providers

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

// Proves: STATE-81, OPENSHIFT-61
func TestInstallerVerificationRecordsAccess(t *testing.T) {
	rt := platformRuntime(t)
	const name = "ocp-east"
	spec := rt.index["OpenShiftCluster/"+name].Spec.(*api.OpenShiftClusterSpec)
	d := clusterInstall{runtime: rt, name: name, spec: spec}
	fixture := &installFixture{digest([]string{rt.active.ID, name}), "cluster-id", "node-id", spec.Release.Version, "example.test/release@sha256:" + strings.Repeat("a", 64)}
	o, err := d.verify(t.Context(), cluster{clusterCommand: fixture}, engine.Record{})
	if err != nil || !o.Verified {
		t.Fatal(o, err)
	}
	got := map[string][]string{}
	for _, fact := range o.Access {
		got[fact.Name] = append(got[fact.Name], fact.Value)
	}
	zone := name + ".clusters.example.test"
	for fact, want := range map[string]string{
		"api":         "https://api." + zone + ":6443",
		"apiInternal": "https://api-int." + zone + ":6443",
		"console":     "https://console-openshift-console.apps." + zone,
		"login":       "kubeadmin",
	} {
		if !slices.Equal(got[fact], []string{want}) {
			t.Fatalf("%s: %v", fact, got[fact])
		}
	}
	if len(got["node"]) != len(spec.Nodes) || !slices.IsSorted(got["node"]) {
		t.Fatal("every verified node, in order", got["node"])
	}
	last := o.Access[len(o.Access)-1]
	if last.Secret != "OpenShiftCluster/"+name || last.Detail != "kubeadmin-password" {
		t.Fatal("the login names its Secret", last)
	}
	data, _ := json.Marshal(o.Access)
	if strings.Contains(string(data), "password\":\"") {
		t.Fatal("a value in the facts", string(data))
	}
}

func accessLayout() cephLayout {
	return cephLayout{
		core: object{"fsid": "fsid-1", "bootstrap": "ceph-1.machines.example.test", "hosts": []object{{"name": "ceph-1.machines.example.test", "machine": "ceph-1"}, {"name": "ceph-2.machines.example.test", "machine": "ceph-2"}}},
		docs: map[string]object{
			"mgmt-gateway":        {"service_type": "mgmt-gateway", "spec": object{"port": 9443, "virtual_ip": "192.0.2.50"}},
			"rgw.default":         {"service_type": "rgw", "service_id": "default", "spec": object{"rgw_frontend_port": 8080}},
			"ingress.rgw.default": {"service_type": "ingress", "spec": object{"backend_service": "rgw.default", "virtual_ip": "192.0.2.51/24", "frontend_port": 443, "ssl": true}},
			"nfs.main":            {"service_type": "nfs", "service_id": "main", "spec": object{"port": 12049}},
			"nfs.plain":           {"service_type": "nfs", "service_id": "plain"},
		},
		delegated: map[string][]string{"mgmt-gateway": {"ceph-1.machines.example.test"}, "nfs.main": {"ceph-1.machines.example.test", "ceph-2.machines.example.test"}, "nfs.plain": {"ceph-2.machines.example.test"}},
	}
}

// Proves: STATE-81, CEPH-80
func TestCephClusterAccess(t *testing.T) {
	spec := &api.CephClusterSpec{Access: api.CephAccess{Dashboard: api.CephDashboard{AdminRef: "dash"}, MonitoringRef: "mon"}}
	d := cephInstall{storage: storage{runtime: &runtime{index: map[string]api.Object{"CephCluster/store": {Spec: spec}}}, cluster: "store"}}
	sha := strings.Repeat("c", 64)
	live := object{
		"dashboard": object{"url": "https://ceph-1.machines.example.test:8443/", "certificateSHA256": sha, "reachable": true},
		"monAddrs":  []any{object{"host": "ceph-2", "address": "192.0.2.12"}, object{"host": "ceph-1", "address": "192.0.2.11"}},
	}
	gateway := object{"endpoint": object{"certificateSHA256": strings.Repeat("d", 64), "reachable": false}}
	want := []engine.Access{
		{Name: "dashboard", Value: "https://ceph-1.machines.example.test:8443/", Detail: "reachable", Fingerprint: sha, Secret: "dash"},
		{Name: "monitor", Value: "192.0.2.11", Detail: "ceph-1"},
		{Name: "monitor", Value: "192.0.2.12", Detail: "ceph-2"},
		{Name: "adminCommand", Value: "bootwright cluster exec --name store --node ceph-1 -- sudo -n ceph --conf /var/lib/bootwright/ceph/fsid-1/ceph.conf --keyring /var/lib/bootwright/ceph/fsid-1/ceph.client.admin.keyring"},
		{Name: "monitoring", Value: "https://192.0.2.50:9443/", Detail: "unreachable", Fingerprint: strings.Repeat("d", 64), Secret: "mon"},
	}
	if got := d.clusterAccess(accessLayout(), live, gateway); !slices.Equal(got, want) {
		t.Fatalf("%+v", got)
	}
	if got := d.clusterAccess(accessLayout(), object{"dashboard": object{"url": "", "certificateSHA256": "", "reachable": false}}, nil); len(got) != 1 || got[0].Name != "adminCommand" {
		t.Fatal("an unproved dashboard and no monitor claim nothing", got)
	}
}

// Proves: STATE-81, CEPH-80
func TestCephEndpointAccess(t *testing.T) {
	l := accessLayout()
	live := object{"endpoint": object{"certificateSHA256": strings.Repeat("e", 64), "reachable": true}}
	for _, tc := range []struct {
		endpoint string
		want     string
	}{{"s3.example.test", "https://s3.example.test/"}, {"", "https://192.0.2.51/"}} {
		got := l.gatewayAccess("rgw.default", tc.endpoint, live)
		if len(got) != 1 || got[0].Value != tc.want || got[0].Detail != "reachable" || got[0].Fingerprint != strings.Repeat("e", 64) {
			t.Fatalf("%+v", got)
		}
	}
	delete(l.docs, "ingress.rgw.default")
	l.delegated["rgw.default"] = []string{"ceph-1.machines.example.test"}
	if got := l.gatewayAccess("rgw.default", "", live); len(got) != 1 || got[0].Value != "http://ceph-1.machines.example.test:8080/" {
		t.Fatalf("a plain gateway names its host and port: %+v", got)
	}
	var nfs []string
	for _, service := range []string{"nfs.main", "nfs.plain", "nfs.absent"} {
		for _, fact := range l.nfsAccess(service) {
			nfs = append(nfs, fact.Value)
		}
	}
	want := []string{"nfs://ceph-1.machines.example.test:12049/", "nfs://ceph-2.machines.example.test:12049/", "nfs://ceph-2.machines.example.test:2049/"}
	if !slices.Equal(nfs, want) {
		t.Fatal(nfs)
	}
}
