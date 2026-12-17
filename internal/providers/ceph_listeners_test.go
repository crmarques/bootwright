package providers

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

func listenerFixture(t *testing.T) (cephInstall, cephJob, *api.CephClusterSpec) {
	t.Helper()
	rt := platformRuntime(t)
	d := cephInstall{storage: storage{runtime: rt, cluster: "ceph-stretch"}}
	spec := rt.index["CephCluster/ceph-stretch"].Spec.(*api.CephClusterSpec)
	layout, err := d.layout("op-" + strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	sum := strings.Repeat("a", 64)
	c := layout.core
	var auxiliary []object
	for _, name := range []string{"alertmanager", "grafana", "haproxy", "keepalived", "nginx", "node_exporter", "oauth2_proxy", "prometheus"} {
		auxiliary = append(auxiliary, object{"image": "registry.example.test/" + name + "@sha256:" + sum, "name": name})
	}
	for i, h := range c["hosts"].([]object) {
		if h["physical"] == true {
			h["hardware"] = object{"uuid": fmt.Sprintf("259218dd-3233-4a47-9232-%012d", i), "macs": []string{fmt.Sprintf("02:00:00:00:00:%02x", i)}}
			h["rootSerial"] = fmt.Sprintf("root-%d", i)
		}
	}
	c["image"], c["registry"], c["auxiliary"] = "registry.example.test/ceph@sha256:"+sum, "registry.example.test", auxiliary
	signer := []object{{"name": "unit", "keyData": "-----BEGIN PGP PUBLIC KEY BLOCK-----\nfixture"}}
	c["packages"] = object{"licenseAccepted": true, "version": "ceph-packages-v1", "signers": object{"ceph": signer, "platform": signer}, "sources": layout.sources, "repositoryProxy": ""}
	return d, cephJob{layout: layout, pin: "pin"}, spec
}

func doneCluster(j cephJob, receipts ...engine.Receipt) engine.Record {
	fsid := textField(j.layout.core, "fsid")
	return engine.Record{Outcome: "done", Identity: fsid, Creator: "op", Attempt: 1, Request: "req", ApprovedPin: j.pin,
		Receipts: append([]engine.Receipt{{Kind: "CephCluster", Name: "ceph-stretch", UID: "incarnation-1", Basis: fsid}}, receipts...)}
}

// Proves: CEPH-103
func TestCephListenersAbsentPlanNothing(t *testing.T) {
	d, j, _ := listenerFixture(t)
	r := doneCluster(j)
	plan, wants, err := d.listenerPlan(j, r, false)
	if err != nil || len(plan) != 0 || len(wants) != 0 {
		t.Fatal("a cluster without listener sources must plan no listener change", plan, err)
	}
	for _, host := range j.layout.core["hosts"].([]object) {
		name := textField(host, "name")
		if !reflect.DeepEqual(listenerRequest(j, name, plan), j.layout.hostRequest(name)) {
			t.Fatal("a done record of this build must keep its host request", name)
		}
	}
	receipts, drifted := listenerReceipts(j, r, wants, map[string]bool{}, r.Identity)
	if len(receipts) != 0 || len(drifted) != 0 {
		t.Fatal("a cluster without listener sources records no listener receipt", receipts, drifted)
	}
	if removal, _, err := d.listenerPlan(j, r, true); err != nil || len(removal) != 0 {
		t.Fatal("a removal of a cluster that never narrowed changes no firewall", removal, err)
	}
}

// Proves: CEPH-101, CEPH-S30
func TestCephListenersNarrowEachListenerHost(t *testing.T) {
	d, j, spec := listenerFixture(t)
	spec.Access.AllowedSources = []string{"203.0.113.0/24"}
	plan, wants, err := d.listenerPlan(j, doneCluster(j), false)
	if err != nil || len(plan) == 0 {
		t.Fatal(plan, err)
	}
	front, back := listenerNames(textField(j.layout.core, "fsid"))
	mgr, _ := pathValue(j.layout.docs["mgr"], "placement.hosts").([]string)
	gateway := j.layout.delegated["mgmt-gateway"]
	if len(mgr) == 0 || len(gateway) == 0 {
		t.Fatal("the example must place a mgr and a mgmt-gateway")
	}
	for host, want := range wants {
		for _, set := range want {
			sources := set["sources"].([]string)
			ports := set["ports"].([]string)
			if !slices.IsSorted(ports) || !slices.IsSorted(sources) {
				t.Fatal("a narrowing must be sorted", host, set)
			}
			switch set["name"] {
			case front:
				if !slices.Contains(gateway, host) || !slices.Equal(ports, []string{"9443/tcp"}) || !slices.Contains(sources, "203.0.113.0/24") {
					t.Fatal("only the gateway's front port takes the declared clients", host, set)
				}
			case back:
				if slices.Contains(sources, "203.0.113.0/24") || !slices.Contains(sources, "198.51.100.50/32") || !slices.Contains(sources, "198.51.100.51/32") {
					t.Fatal("the internal set holds the cluster and the gateway addresses, never the clients", host, set)
				}
				if slices.Contains(mgr, host) && (!slices.Contains(ports, "8443/tcp") || !slices.Contains(ports, "9283/tcp")) {
					t.Fatal("a mgr host narrows the dashboard and the Prometheus module", host, set)
				}
			default:
				t.Fatal("unowned narrowing name", set["name"])
			}
		}
	}
	for _, host := range mgr {
		if _, ok := wants[host]; !ok {
			t.Fatal("a mgr host must be narrowed", host)
		}
	}
	var requests []object
	for _, host := range j.layout.core["hosts"].([]object) {
		requests = append(requests, listenerRequest(j, textField(host, "name"), plan))
	}
	data, err := json.Marshal(requests)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "-B", "-c", `
import sys,json
sys.path.insert(0,"../../ansible/collections")
from ansible_collections.bootwright.core.plugins.module_utils import ceph_core
for req in json.load(sys.stdin):
    ceph_core.host_request(req)
`)
	cmd.Stdin = strings.NewReader(string(data))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("listener host request: %v\n%s", err, out)
	}
}

// Proves: CEPH-103, CEPH-S30
func TestCephListenersPlanAnUpdateFromTheirReceipts(t *testing.T) {
	d, j, spec := listenerFixture(t)
	spec.Access.AllowedSources = []string{"203.0.113.0/24"}
	r := doneCluster(j)
	plan, wants, err := d.listenerPlan(j, r, false)
	if err != nil {
		t.Fatal(err)
	}
	unnarrowed, narrowed := map[string]bool{}, map[string]bool{}
	for host := range plan {
		unnarrowed[host], narrowed[host] = false, true
	}
	receipts, drifted := listenerReceipts(j, r, wants, unnarrowed, r.Identity)
	if len(receipts) != 0 || len(drifted) != len(plan) {
		t.Fatal("a new narrowing has no baseline yet", receipts, drifted)
	}
	o := listenerObservation(engine.Observation{State: "present", Verified: true, Identity: r.Identity, Pin: j.pin}, r, d.cluster)
	if o.State != "present" || o.Verified || !o.LiveDrift || o.Identity != r.Identity || !strings.Contains(o.Note, "CephCluster/ceph-stretch") {
		t.Fatal("new listener sources of a done cluster must plan an update, never a refusal", o)
	}
	signOn := engine.Observation{State: "present", LiveDrift: true, Identity: r.Identity, Pin: j.pin, Note: "Add the dashboard sign-on of CephCluster/ceph-stretch"}
	if both := listenerObservation(signOn, r, d.cluster); !both.LiveDrift || !strings.HasPrefix(both.Note, signOn.Note+"; ") || !strings.Contains(both.Note, "listener sources") {
		t.Fatal("a sign-on change and a listener change of one observation must both be reported", both.Note)
	}
	acting := r
	acting.Outcome, acting.Attempt = "unknown", 2
	if o := listenerObservation(o, acting, d.cluster); o.State != "partial" || !o.Stopped || !o.RetrySafe || o.Pin != j.pin {
		t.Fatal("an interrupted listener update must be retryable", o)
	}
	receipts, drifted = listenerReceipts(j, r, wants, narrowed, r.Identity)
	if len(drifted) != 0 || len(receipts) != len(plan) {
		t.Fatal("a proved narrowing records its receipt", receipts, drifted)
	}
	r.Receipts = append(r.Receipts, receipts...)
	if again, _ := listenerReceipts(j, r, wants, narrowed, r.Identity); !slices.Equal(again, receipts) {
		t.Fatal("an unchanged narrowing must keep its receipt")
	}
	if _, drifted = listenerReceipts(j, r, wants, unnarrowed, r.Identity); len(drifted) != len(plan) {
		t.Fatal("a removed rule is a live change")
	}
	spec.Access.AllowedSources = nil
	plan, wants, err = d.listenerPlan(j, r, false)
	if err != nil || len(plan) != len(receipts) || len(wants) != 0 {
		t.Fatal("a dropped field must take back what the receipts name", plan, err)
	}
	front, back := listenerNames(r.Identity)
	for host, p := range plan {
		if len(p["narrow"].([]object)) != 0 || !slices.Equal(p["widen"].([]string), []string{front, back}) {
			t.Fatal("a host without a narrowing widens both owned names", host, p)
		}
	}
	if after, _ := listenerReceipts(j, r, wants, narrowed, r.Identity); len(after) != 0 {
		t.Fatal("a widened host drops its receipt", after)
	}
	removal, _, err := d.listenerPlan(j, r, true)
	if err != nil || len(removal) != len(receipts) {
		t.Fatal("the removal widens every host that a receipt names", removal, err)
	}
}
