package providers

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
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
		proxy := signed.unitOf("oauth2-proxy")
		if proxy < 0 {
			t.Fatal("missing proxy")
		}
		data, err := json.Marshal(signed.units[proxy].request)
		if err != nil {
			t.Fatal(err)
		}
		for _, option := range []string{`"provider_display_name":"Example SSO"`, `"allowlist_domains":[".example.test"]`, `"redirect_url":"https://`} {
			if !strings.Contains(string(data), option) {
				t.Fatalf("missing public option %s", option)
			}
		}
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

// Proves: CEPH-95
func TestCephGatewayWithoutSignOnListsNoProxy(t *testing.T) {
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
		t.Fatal("a request without a sign-on must list no oauth2-proxy")
	}
	if units, adding := j.unsigned(j.pin); adding || units != nil || j.slotless() != "" {
		t.Fatal("a cluster without a sign-on is no addition")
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

type suspensionRunner struct {
	calls   []string
	lent    [][]string
	values  []object
	drift   bool
	refusal error
	ready   bool
}

func (f *suspensionRunner) Local(_ context.Context, book runner.Book, variables any) ([]byte, error) {
	vars := variables.(object)
	req := vars["bootwright_ceph_request"].(object)
	f.calls = append(f.calls, book.Path+" "+unitType(nativeUnit{request: req}))
	var lent []string
	for name := range vars["bootwright_ceph_material"].(map[string]string) {
		lent = append(lent, name)
	}
	slices.Sort(lent)
	f.lent = append(f.lent, lent)
	values, _ := vars["bootwright_ceph_values"].(object)
	f.values = append(f.values, values)
	hash := vars["bootwright_ceph_digest"]
	switch book.Path {
	case "storage/signon_suspend_prepare.yml":
		return json.Marshal(object{"evidence": object{"version": suspensionEvidence, "request": hash, "state": "prepared", "changed": false, "baseline": []object{{"name": "grafana.a", "configured": "2026-01-01T00:00:00"}}}})
	case "storage/signon_suspend.yml":
		return json.Marshal(object{"evidence": object{"version": suspensionEvidence, "request": hash, "state": "suspended", "changed": true, "baseline": []object{}}})
	case "storage/signon_resume.yml":
		if f.refusal != nil {
			return nil, f.refusal
		}
	case "storage/core_observe.yml":
		if values["signOn"] == "suspended" {
			if f.drift {
				return nil, &runner.PlayError{Reason: protocol.NewText("sign-on-suspension-drift")}
			}
			return json.Marshal(object{"evidence": object{"version": suspensionEvidence, "request": hash, "state": "suspended", "changed": false, "baseline": []object{}}})
		}
		return json.Marshal(object{"evidence": object{"request": hash, "fsid": req["fsid"], "owner": req["owner"], "action": req["action"], "ready": f.ready, "exists": true, "owned": true, "partial": false, "removed": false}})
	}
	return json.Marshal(object{"evidence": object{"request": hash, "fsid": req["fsid"], "owner": req["owner"], "action": req["action"], "ready": true}})
}

type signOnFixture struct {
	d     cephInstall
	j     cephJob
	local *suspensionRunner
}

func newSignOnFixture(t *testing.T, suspended *bool) signOnFixture {
	t.Helper()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "operator"}).Init(t.Context(), "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := &api.CephClusterSpec{Access: api.CephAccess{Dashboard: api.CephDashboard{OIDC: &api.CephOIDC{ProviderRef: "idp", Suspended: suspended}}}}
	local := &suspensionRunner{ready: true}
	rt := &runtime{active: c, op: &engine.Operation{Plan: &plan.Plan{}}, index: map[string]api.Object{"CephCluster/store": {Spec: spec}}}
	d := cephInstall{storage: storage{runtime: rt, cluster: "store"}, local: local}
	l := cephLayout{core: object{"version": "ceph-core-v1", "action": "cluster", "fsid": "fsid-1", "owner": "owner"}}
	var units []nativeUnit
	for _, kind := range []string{"mgmt-gateway", "oauth2-proxy"} {
		units = append(units, l.unit("service", object{"type": kind, "id": ""}))
	}
	j := cephJob{layout: l, units: units, keys: map[string][]byte{"knownHosts": []byte("known"), "sshKey0": []byte("key"), "dashboardPassword": []byte("secret")}}
	return signOnFixture{d, j, local}
}

func signOnRecord(outcome, uid string) engine.Record {
	r := engine.Record{Outcome: outcome, Identity: "fsid-1", Creator: "op", Receipts: []engine.Receipt{{Kind: "CephCluster", Name: "store", UID: "incarnation-1", Basis: "fsid-1"}}}
	if uid != "" {
		r.Receipts = append(r.Receipts, engine.Receipt{Kind: signOnReceipt, Name: "store", UID: uid, Basis: "fsid-1"})
	}
	return r
}

// Proves: CEPH-95, CEPH-97, CEPH-98
func TestCephSignOnActionFollowsTheDeclaration(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		suspended *bool
		uid, want string
	}{
		{nil, "", "add"},
		{&yes, "", "add"},
		{nil, "active/1", ""},
		{&no, "active/3", ""},
		{&yes, "active/1", "suspend"},
		{&yes, "suspended/1", "suspend"},
		{nil, "suspended/2", "resume"},
		{&no, "suspended/2", "resume"},
	} {
		f := newSignOnFixture(t, tc.suspended)
		if got := f.d.signOnAction(f.j, signOnRecord("done", tc.uid)); got != tc.want {
			t.Errorf("suspended %v, receipt %q: got %q, want %q", tc.suspended, tc.uid, got, tc.want)
		}
	}
}

// Proves: CEPH-97, CEPH-S25
func TestCephSignOnSuspendReusesItsBaseline(t *testing.T) {
	yes := true
	f := newSignOnFixture(t, &yes)
	r := signOnRecord("unknown", "active/1")
	if err := f.d.changeSignOn(t.Context(), f.j, r, "suspend"); err != nil {
		t.Fatal(err)
	}
	want := []string{"storage/signon_suspend_prepare.yml oauth2-proxy", "storage/signon_suspend.yml oauth2-proxy"}
	if !reflect.DeepEqual(f.local.calls, want) {
		t.Fatal(f.local.calls)
	}
	for _, lent := range f.local.lent {
		if !reflect.DeepEqual(lent, []string{"knownHosts", "sshKey0"}) {
			t.Fatal("a suspension must lend only the SSH material", lent)
		}
	}
	baseline := f.local.values[1]["signOnBaseline"]
	if baseline != `{"baseline":[{"configured":"2026-01-01T00:00:00","name":"grafana.a"}]}` {
		t.Fatal("the suspension must carry the recorded baseline", baseline)
	}
	f.local.calls = nil
	if err := f.d.changeSignOn(t.Context(), f.j, r, "suspend"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.local.calls, want[1:]) || f.local.values[2]["signOnBaseline"] != baseline {
		t.Fatal("a repeat after an interruption must reuse the recorded baseline", f.local.calls)
	}
	f.local.calls = nil
	if err := f.d.changeSignOn(t.Context(), f.j, signOnRecord("unknown", "active/2"), "suspend"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.local.calls, want) {
		t.Fatal("a new cycle must read its own baseline", f.local.calls)
	}
}

// Proves: CEPH-98, CEPH-S25
func TestCephSignOnResumeAppliesTheSameSignOn(t *testing.T) {
	f := newSignOnFixture(t, nil)
	if err := f.d.changeSignOn(t.Context(), f.j, signOnRecord("unknown", "suspended/1"), "resume"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.local.calls, []string{"storage/signon_resume.yml oauth2-proxy"}) {
		t.Fatal(f.local.calls)
	}
	f.local.refusal = &runner.PlayError{Reason: protocol.NewText("sign-on-provider-unreachable")}
	err := f.d.changeSignOn(t.Context(), f.j, signOnRecord("unknown", "suspended/1"), "resume")
	var play *runner.PlayError
	if !errors.As(err, &play) || !play.Reason.Equal("sign-on-provider-unreachable") {
		t.Fatal("a resume while the identity provider is down must name it", err)
	}
}

// Proves: CEPH-97, CEPH-98, CEPH-99, CEPH-S25
func TestCephSignOnObservation(t *testing.T) {
	yes := true
	for _, tc := range []struct {
		name      string
		suspended *bool
		record    engine.Record
		drift     bool
		ready     bool
		calls     []string
		uid       string
		note      string
		partial   bool
	}{
		{"suspended and clean", &yes, signOnRecord("done", "suspended/1"), false, true, []string{"storage/core_observe.yml oauth2-proxy"}, "suspended/1", "", false},
		{"suspended and back", &yes, signOnRecord("done", "suspended/1"), true, true, []string{"storage/core_observe.yml oauth2-proxy"}, "suspended/1", "Suspend the dashboard sign-on of CephCluster/store again: its oauth2-proxy or single sign-on came back", false},
		{"suspension wanted", &yes, signOnRecord("done", "active/1"), false, true, nil, "active/1", "Suspend the dashboard sign-on of CephCluster/store", false},
		{"resume wanted", nil, signOnRecord("done", "suspended/1"), false, true, nil, "suspended/1", "Resume the dashboard sign-on of CephCluster/store", false},
		{"suspended by the run", &yes, signOnRecord("unknown", "active/2"), false, true, []string{"storage/core_observe.yml oauth2-proxy"}, "suspended/2", "", false},
		{"interrupted suspension", &yes, signOnRecord("unknown", "active/2"), true, true, []string{"storage/core_observe.yml oauth2-proxy"}, "", "", true},
		{"resumed by the run", nil, signOnRecord("unknown", "suspended/2"), false, true, []string{"storage/core_observe.yml oauth2-proxy"}, "active/3", "", false},
		{"interrupted resume", nil, signOnRecord("unknown", "suspended/2"), false, false, []string{"storage/core_observe.yml oauth2-proxy"}, "", "", true},
		{"active", nil, signOnRecord("done", "active/3"), false, true, []string{"storage/core_observe.yml oauth2-proxy"}, "active/3", "", false},
	} {
		f := newSignOnFixture(t, tc.suspended)
		f.local.drift, f.local.ready = tc.drift, tc.ready
		_, signed := signOnOf(tc.record)
		got, err := f.d.observeSignOn(t.Context(), f.j, tc.record, "fsid-1", signed && tc.record.Outcome != "done")
		if err != nil {
			t.Fatal(tc.name, err)
		}
		uid := ""
		if got.receipt != nil {
			uid = got.receipt.UID
		}
		if !reflect.DeepEqual(f.local.calls, tc.calls) || uid != tc.uid || got.drift != tc.note || got.partial != tc.partial {
			t.Errorf("%s: calls %v, receipt %q, drift %q, partial %v", tc.name, f.local.calls, uid, got.drift, got.partial)
		}
		for i, values := range f.local.values {
			if tc.suspended != nil && values["signOn"] != "suspended" || !reflect.DeepEqual(f.local.lent[i], []string{"knownHosts", "sshKey0"}) && tc.suspended != nil {
				t.Errorf("%s: a suspended sign-on is read without its identity provider and its Secrets", tc.name)
			}
		}
	}
}

// Proves: CEPH-95
func TestCephSignOnAdditionResumesAfterInterruption(t *testing.T) {
	f := newSignOnFixture(t, nil)
	if err := f.d.changeSignOn(t.Context(), f.j, signOnRecord("unknown", ""), "add"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.local.calls, []string{"storage/core_observe.yml oauth2-proxy"}) {
		t.Fatal("a sign-on that became ready before the interruption must not be applied again", f.local.calls)
	}
	f.local.calls, f.local.ready = nil, false
	if err := f.d.changeSignOn(t.Context(), f.j, signOnRecord("unknown", ""), "add"); err != nil {
		t.Fatal(err)
	}
	want := []string{"storage/core_observe.yml oauth2-proxy", "storage/core_apply.yml mgmt-gateway", "storage/core_apply.yml oauth2-proxy"}
	if !reflect.DeepEqual(f.local.calls, want) {
		t.Fatal(f.local.calls)
	}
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
