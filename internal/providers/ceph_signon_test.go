package providers

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
)

func signOnJob(t *testing.T, d storage) cephJob {
	t.Helper()
	l, err := d.layout("op-" + strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	units, err := d.units(l, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	j := cephJob{layout: l, units: units}
	pinned := []any{l.core}
	for _, u := range units {
		pinned = append(pinned, u.request)
	}
	j.pin = digest(pinned)
	return j
}

func unsignedSpec(spec *api.CephClusterSpec, auth any) {
	spec.Access.Dashboard.OIDC = nil
	for i, doc := range spec.Orchestration.Services {
		if doc["service_type"] != "mgmt-gateway" {
			continue
		}
		data, _ := json.Marshal(doc)
		var clone map[string]any
		_ = json.Unmarshal(data, &clone)
		if auth == nil {
			delete(clone["spec"].(map[string]any), "enable_auth")
		} else {
			clone["spec"].(map[string]any)["enable_auth"] = auth
		}
		spec.Orchestration.Services[i] = clone
	}
}

// Proves: CEPH-95, CEPH-S23
func TestCephSignOnAdditionMovesOnlyItsOwnRequests(t *testing.T) {
	for _, auth := range []any{nil, false, true} {
		rt := platformRuntime(t)
		d := storage{runtime: rt, cluster: "ceph-stretch"}
		signed := signOnJob(t, d)
		unsignedSpec(rt.index["CephCluster/ceph-stretch"].Spec.(*api.CephClusterSpec), auth)
		before := signOnJob(t, d)
		if !reflect.DeepEqual(before.layout.core, withoutSlot(signed.layout.core)) || reflect.DeepEqual(before.layout.core, signed.layout.core) {
			t.Fatal("declaring a sign-on must add only the oauth2-proxy slot to the cluster's core request")
		}
		dependent := func(j cephJob) cephJob {
			pool := cephJob{layout: j.layout, units: []nativeUnit{j.layout.unit("pool", object{"name": "rbd"})}}
			pool.pin = digest([]any{pool.layout.core, pool.units[0].request})
			return pool
		}
		if dependent(signed).slotless() != dependent(before).pin || dependent(before).slotless() != "" {
			t.Fatal("a dependent request frozen before the sign-on must differ only by its slot")
		}
		units, ok := signed.unsigned(before.pin)
		if !ok || len(units) != len(before.units) {
			t.Fatal("a sign-on added to a built cluster is not recognized as an addition", auth)
		}
		for i := range units {
			if !reflect.DeepEqual(units[i].request, before.units[i].request) {
				t.Fatalf("unit %d differs from the recorded request", i)
			}
		}
		if signed.unitOf("oauth2-proxy") < 0 || before.unitOf("oauth2-proxy") >= 0 {
			t.Fatal("only the declared sign-on has an oauth2-proxy unit")
		}
	}
}

// Proves: CEPH-95, CEPH-96
func TestCephGatewayWithoutSignOnKeepsItsRequests(t *testing.T) {
	rt := platformRuntime(t)
	d := storage{runtime: rt, cluster: "ceph-stretch"}
	unsignedSpec(rt.index["CephCluster/ceph-stretch"].Spec.(*api.CephClusterSpec), nil)
	j := signOnJob(t, d)
	if j.unitOf("mgmt-gateway") < 0 || j.unitOf("oauth2-proxy") >= 0 {
		t.Fatal("the fixture must hold a gateway and no sign-on")
	}
	data, err := json.Marshal(append([]any{j.layout.core}, j.units))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "oauth2-proxy") {
		t.Fatal("a cluster without a sign-on must keep the requests it was built with")
	}
	installed := engine.Record{Outcome: "done", Identity: "fsid", ApprovedPin: j.pin}
	if units, adding := j.unsigned(installed.ApprovedPin); adding || units != nil || j.slotless() != "" {
		t.Fatal("an installed cluster without a sign-on is no addition")
	}
	if _, err := (cephInstall{storage: d}).fixedChange(installed); err != nil {
		t.Fatal("an installed cluster takes its baseline without a block", err)
	}
}

// Proves: CEPH-95, CEPH-S23
func TestCephSignOnAdditionRefusesAnyOtherChange(t *testing.T) {
	rt := platformRuntime(t)
	d := storage{runtime: rt, cluster: "ceph-stretch"}
	signed := signOnJob(t, d)
	spec := rt.index["CephCluster/ceph-stretch"].Spec.(*api.CephClusterSpec)
	unsignedSpec(spec, nil)
	spec.Topology.Hosts[0].Labels = append(spec.Topology.Hosts[0].Labels, "extra")
	before := signOnJob(t, d)
	if _, ok := signed.unsigned(before.pin); ok {
		t.Fatal("a sign-on addition that also changes a host label must not be admitted")
	}
	if _, ok := signed.unsigned(signed.pin); ok {
		t.Fatal("a cluster that already holds its sign-on is no addition")
	}
}

type unitRunner struct{ applied []string }

func (f *unitRunner) Local(_ context.Context, book runner.Book, variables any) ([]byte, error) {
	vars := variables.(object)
	req := vars["bootwright_ceph_request"].(object)
	f.applied = append(f.applied, book.Path+" "+unitType(nativeUnit{request: req}))
	return json.Marshal(object{"evidence": object{"request": vars["bootwright_ceph_digest"], "fsid": req["fsid"], "owner": req["owner"], "action": req["action"], "ready": true}})
}

// Proves: CEPH-95
func TestCephSignOnAdditionAppliesTheGatewayThenTheSignOn(t *testing.T) {
	l := cephLayout{core: object{"version": "ceph-core-v1", "action": "cluster", "fsid": "fsid-1", "owner": "owner"}}
	var units []nativeUnit
	for _, kind := range []string{"monitoring", "mgmt-gateway", "oauth2-proxy"} {
		units = append(units, l.unit("service", object{"type": kind, "id": ""}))
	}
	local := &unitRunner{}
	d := cephInstall{storage: storage{runtime: &runtime{index: map[string]api.Object{}}, cluster: "store"}, local: local}
	j := cephJob{layout: l, units: units, keys: map[string][]byte{"knownHosts": []byte("known")}}
	if err := d.addSignOn(t.Context(), j); err != nil {
		t.Fatal(err)
	}
	want := []string{"storage/core_apply.yml mgmt-gateway", "storage/core_apply.yml oauth2-proxy"}
	if !reflect.DeepEqual(local.applied, want) {
		t.Fatal(local.applied)
	}
}
