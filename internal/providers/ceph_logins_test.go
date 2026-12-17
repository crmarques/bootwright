package providers

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type loginCall struct {
	book, login string
	request     object
	material    []string
	update      map[string]any
	grafana     string
}

type loginRunner struct {
	calls []loginCall
	fail  string
}

func (f *loginRunner) Local(_ context.Context, book runner.Book, variables any) ([]byte, error) {
	vars := variables.(object)
	paths := vars["bootwright_ceph_material"].(map[string]string)
	call := loginCall{book: book.Path, login: textField(vars["bootwright_ceph_values"].(object), "login"), request: vars["bootwright_ceph_request"].(object)}
	for name := range paths {
		call.material = append(call.material, name)
	}
	slices.Sort(call.material)
	if path, ok := paths["update"]; ok {
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &call.update) != nil {
			return nil, errors.New("unreadable update")
		}
	}
	if path, ok := paths["grafanaAdminPassword"]; ok {
		data, _ := os.ReadFile(path)
		call.grafana = string(data)
	}
	f.calls = append(f.calls, call)
	if f.fail == call.login+" "+book.Path {
		f.fail = ""
		return nil, errors.New("interrupted")
	}
	if out, ok := vars["bootwright_ceph_output"].(object); ok {
		guard := `{"guard":{"login":"` + call.login + `"},"password":"discarded"}`
		if err := os.WriteFile(out["guard"].(string), []byte(guard), 0600); err != nil {
			return nil, err
		}
	}
	return json.Marshal(object{"evidence": object{"proved": true, "request": vars["bootwright_ceph_digest"]}})
}

type loginFixture struct {
	d      cephInstall
	j      cephJob
	record engine.Record
	local  *loginRunner
}

func loginSecret(t *testing.T, c workspace.Context, name, kind, value, prior string) string {
	t.Helper()
	data := value
	if kind == "usernamePassword" {
		data = "username: admin\npassword: " + value
	}
	id, err := c.Set(name, &api.SecretSpec{Type: kind}, "", "", []byte(data), prior, false)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func newLoginFixture(t *testing.T, renew bool) loginFixture {
	t.Helper()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "operator"}).Init(t.Context(), "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string][2]string{"dash": {"usernamePassword", "dash-old"}, "mon": {"usernamePassword", "mon-old"}, "graf": {"token", "graf-old"}}
	pins, recorded := map[string]string{}, map[string]string{}
	for name, spec := range refs {
		recorded[name] = loginSecret(t, c, name, spec[0], spec[1], "")
		pins[name] = recorded[name]
		if renew {
			pins[name] = loginSecret(t, c, name, spec[0], spec[1][:len(spec[1])-3]+"new", recorded[name])
		}
	}
	spec := &api.CephClusterSpec{Access: api.CephAccess{Dashboard: api.CephDashboard{AdminRef: "dash"}, MonitoringRef: "mon", GrafanaRef: "graf"}}
	op := &engine.Operation{Plan: &plan.Plan{}, SecretVersions: pins}
	local := &loginRunner{}
	rt := &runtime{active: c, op: op, read: credentials(c, pins), index: map[string]api.Object{"CephCluster/store": {Spec: spec}}}
	d := cephInstall{storage: storage{runtime: rt, cluster: "store"}, local: local}
	l := cephLayout{core: object{"version": "ceph-core-v1", "action": "cluster", "fsid": "fsid-1"}}
	monitoring := l.unit("service", object{"type": "monitoring", "id": ""})
	monitoring.bind("grafana", "/spec/initial_admin_password", "graf", "token", "grafanaAdminPassword")
	gateway := l.unit("service", object{"type": "mgmt-gateway", "id": "", "monitoring": []string{"grafana", "prometheus"}})
	gateway.output = "monitoring"
	j := cephJob{layout: l, units: []nativeUnit{monitoring, gateway}, keys: map[string][]byte{"knownHosts": []byte("known"), "sshKey0": []byte("key")}}
	r := engine.Record{Outcome: "done", Identity: "fsid-1", Creator: "op", Attempt: 2, Request: "req", Receipts: []engine.Receipt{{Kind: "CephCluster", Name: "store", UID: "incarnation-1", Basis: "fsid-1"}}}
	for name, login := range map[string]string{"dash": "dashboard", "mon": "prometheus", "graf": "grafana"} {
		r.Receipts = append(r.Receipts, engine.Receipt{Kind: loginReceipt, Name: login, UID: name + "@" + recorded[name], Basis: "fsid-1"})
	}
	return loginFixture{d, j, r, local}
}

func names(pending []loginRenewal) []string {
	var out []string
	for _, l := range pending {
		out = append(out, l.name)
	}
	return out
}

// Proves: CEPH-S14, CEPH-49
func TestCephLoginUnchangedPlansNoUpdate(t *testing.T) {
	f := newLoginFixture(t, false)
	pending, err := f.d.renewals(f.j, f.record)
	if err != nil || len(pending) != 0 {
		t.Fatal(names(pending), err)
	}
	for _, receipt := range f.d.loginReceipts(f.j, pending, "fsid-1") {
		if !slices.Contains(f.record.Receipts, receipt) {
			t.Fatal("an unchanged login moved its receipt", receipt)
		}
	}
	if err = f.d.renewLogins(t.Context(), f.j, f.record, pending); err != nil || len(f.local.calls) != 0 {
		t.Fatal("an unchanged login must run no vendor command", f.local.calls, err)
	}
}

// Proves: CEPH-49
func TestCephDoneRecordWithoutLoginReceiptRefuses(t *testing.T) {
	f := newLoginFixture(t, false)
	created := f.record
	created.Outcome, created.Receipts = "unknown", created.Receipts[:1]
	if pending, err := f.d.renewals(f.j, created); err != nil || len(pending) != 0 {
		t.Fatal("the first observation after the creation records the logins", names(pending), err)
	}
	done := f.record
	done.Receipts = slices.DeleteFunc(slices.Clone(done.Receipts), func(p engine.Receipt) bool { return p.Name == "prometheus" })
	if _, err := f.d.renewals(f.j, done); err != unverifiedCeph {
		t.Fatal("a done record without a login receipt was accepted", err)
	}
}

// Proves: CEPH-S14, CEPH-49
func TestCephLoginRenewalPlansUpdate(t *testing.T) {
	f := newLoginFixture(t, true)
	pending, err := f.d.renewals(f.j, f.record)
	if err != nil || !slices.Equal(names(pending), []string{"dashboard", "prometheus", "grafana"}) {
		t.Fatal(names(pending), err)
	}
	o := renewalObservation(engine.Observation{State: "present", Verified: true, Identity: "fsid-1", Pin: "pin"}, f.record, "store", pending)
	if o.State != "present" || o.Verified || !o.LiveDrift || o.Identity != "fsid-1" {
		t.Fatal("a renewed login of a done cluster must plan an update", o)
	}
	interrupted := f.record
	interrupted.Outcome = "unknown"
	if o := renewalObservation(o, interrupted, "store", pending); o.State != "partial" || !o.Stopped || !o.RetrySafe || o.Pin != "pin" {
		t.Fatal("an interrupted login update must be retryable", o)
	}
	for _, receipt := range f.d.loginReceipts(f.j, pending, "fsid-1") {
		if !slices.Contains(f.record.Receipts, receipt) {
			t.Fatal("a pending login must keep its proved version", receipt)
		}
	}
	prior, err := f.d.priorLogins(pending)
	if err != nil || string(prior["dashboard"]) != "dash-old" || string(prior["prometheus"]) != "mon-old" || prior["grafana"] != nil {
		t.Fatal(prior, err)
	}
	if !acceptedLogin([]byte("dash-old"), []byte("dash-new"), prior["dashboard"]) || acceptedLogin([]byte("other"), []byte("dash-new"), prior["dashboard"]) {
		t.Fatal("a pending dashboard login must accept exactly the old or the new value")
	}

	if err = f.d.renewLogins(t.Context(), f.j, f.record, pending); err != nil {
		t.Fatal(err)
	}
	want := []struct{ login, book, action, service string }{
		{"dashboard", "storage/admin_prepare_credentials.yml", "cluster", ""},
		{"dashboard", "storage/admin_update_credentials.yml", "cluster", ""},
		{"prometheus", "storage/admin_prepare_credentials.yml", "service", "mgmt-gateway"},
		{"prometheus", "storage/admin_update_credentials.yml", "service", "mgmt-gateway"},
		{"grafana", "storage/admin_update_credentials.yml", "service", "monitoring"},
	}
	if len(f.local.calls) != len(want) {
		t.Fatal(f.local.calls)
	}
	for i, w := range want {
		got := f.local.calls[i]
		service, _ := got.request["service"].(object)
		if got.login != w.login || got.book != w.book || got.request["action"] != w.action || w.service != "" && service["type"] != w.service {
			t.Fatalf("call %d: %+v", i, got)
		}
	}
	dashboard := f.local.calls[1].update
	if dashboard["password"] != "dash-new" || dashboard["guard"].(map[string]any)["login"] != "dashboard" || dashboard["user"] != nil {
		t.Fatal("dashboard update input", dashboard)
	}
	prometheus := f.local.calls[3].update
	active, _ := prometheus["active"].(map[string]any)
	if prometheus["password"] != "mon-new" || prometheus["user"] != "admin" || active["password"] != "mon-old" || active["user"] != "admin" {
		t.Fatal("monitoring update input", prometheus)
	}
	grafana := f.local.calls[4]
	if grafana.update["password"] != "graf-new" || grafana.grafana != "graf-old" || grafana.update["guard"].(map[string]any)["incarnation"] != "incarnation-1" {
		t.Fatal("grafana update input", grafana)
	}
	if !slices.Equal(grafana.material, []string{"grafanaAdminPassword", "knownHosts", "sshKey0", "update"}) {
		t.Fatal(grafana.material)
	}
	if after, err := f.d.renewals(f.j, f.record); err != nil || len(after) != 0 {
		t.Fatal("a proved login change must not be planned again", names(after), err)
	}
}

// Proves: CEPH-S14, CEPH-49
func TestCephLoginRenewalResumesFromItsGuard(t *testing.T) {
	f := newLoginFixture(t, true)
	pending, err := f.d.renewals(f.j, f.record)
	if err != nil {
		t.Fatal(err)
	}
	f.local.fail = "dashboard storage/admin_update_credentials.yml"
	if f.d.renewLogins(t.Context(), f.j, f.record, pending) == nil || f.local.fail != "" {
		t.Fatal("the failed update must fail the step")
	}
	f.local.calls = nil
	if err = f.d.renewLogins(t.Context(), f.j, f.record, pending); err != nil {
		t.Fatal(err)
	}
	if first := f.local.calls[0]; first.login != "dashboard" || first.book != "storage/admin_update_credentials.yml" {
		t.Fatal("the repeat must reuse the recorded guard, not prepare again", first)
	}
}

// Proves: CEPH-49
func TestCephLoginOfAnotherSecretPlansUpdate(t *testing.T) {
	f := newLoginFixture(t, false)
	for i, p := range f.record.Receipts {
		if p.Kind == loginReceipt && p.Name == "dashboard" {
			_, version, _ := strings.Cut(p.UID, "@")
			f.record.Receipts[i].UID = "dash-prior@" + version
		}
	}
	pending, err := f.d.renewals(f.j, f.record)
	if err != nil || !slices.Equal(names(pending), []string{"dashboard"}) || pending[0].priorRef != "dash-prior" || pending[0].ref != "dash" {
		t.Fatal("a login that names another Secret must change the running login in place", names(pending), err)
	}
}

// Proves: CEPH-52
func TestCephChangedClusterNamesItsCause(t *testing.T) {
	done := engine.Record{Outcome: "done", Request: "before"}
	if code, _ := diagnostics.RefusalCode(movedPin(true, done, plan.Step{Request: "after"})); code != "ceph.change-unsupported" {
		t.Fatal("a declared change that no path applies must name its cause", code)
	}
	if movedPin(true, done, plan.Step{Request: "before"}) != unverifiedCeph || movedPin(false, done, plan.Step{Request: "after"}) != unverifiedCeph {
		t.Fatal("a moved pin under an unchanged request, or of a resource, stays unverified")
	}
}

// Proves: CEPH-S14, CEPH-49
func TestCephLoginNeedsNoServiceReview(t *testing.T) {
	cluster := api.Object{Kind: api.CephCluster, Metadata: api.Metadata{Name: "store"}, Spec: &api.CephClusterSpec{Access: api.CephAccess{
		SSH: api.CephSSH{KeyPairRef: "ssh"}, Dashboard: api.CephDashboard{AdminRef: "dash"}, MonitoringRef: "mon", GrafanaRef: "graf"}}}
	objects := []api.Object{cluster}
	for _, name := range []string{"dash", "mon", "graf"} {
		if !cephLoginOnly(objects, name, []string{"CephCluster/store"}) {
			t.Fatal("a Ceph login of one cluster needs no review", name)
		}
	}
	if cephLoginOnly(objects, "ssh", []string{"CephCluster/store"}) || cephLoginOnly(objects, "dash", []string{"CephCluster/store", "AddonBinding/reader"}) {
		t.Fatal("a non-login or shared Secret keeps the service review")
	}
}
