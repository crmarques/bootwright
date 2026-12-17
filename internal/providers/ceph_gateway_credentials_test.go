package providers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

type gatewayRunner struct {
	books    []string
	material map[string]string
	state    string
	fsid     string
}

func (f *gatewayRunner) Local(_ context.Context, book runner.Book, variables any) ([]byte, error) {
	vars := variables.(object)
	f.books = append(f.books, book.Path)
	f.material = map[string]string{}
	for name, path := range vars["bootwright_ceph_material"].(map[string]string) {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		f.material[name] = string(data)
	}
	req := vars["bootwright_ceph_request"].(object)
	return json.Marshal(object{"evidence": object{"version": gatewayUpdateEvidence, "request": vars["bootwright_ceph_digest"], "owner": req["owner"],
		"fsid": f.fsid, "gateway": "rgw-default", "state": f.state, "daemons": 2}})
}

type gatewayFixture struct {
	d      cephInstall
	j      cephJob
	unit   nativeUnit
	record engine.Record
	local  *gatewayRunner
}

func newGatewayFixture(t *testing.T, renew bool) gatewayFixture {
	t.Helper()
	c := newLoginFixture(t, false).d.active
	values := map[string][2]string{"rgw-bind": {"bind-old", "bind-new"}, "rgw-sts": {"AAAAbbbbCCCCdd01", "AAAAbbbbCCCCdd02"}}
	pins, recorded := map[string]string{}, map[string]string{}
	for name, v := range values {
		recorded[name] = loginSecret(t, c, name, "token", v[0], "")
		pins[name] = recorded[name]
		if renew {
			pins[name] = loginSecret(t, c, name, "token", v[1], recorded[name])
		}
	}
	gateway := &api.Object{Kind: api.CephObjectGateway, Metadata: api.Metadata{Name: "rgw-default"}, Spec: &api.CephObjectGatewaySpec{}}
	op := &engine.Operation{Plan: &plan.Plan{}, SecretVersions: pins}
	local := &gatewayRunner{state: "completed", fsid: "fsid-1"}
	rt := &runtime{active: c, op: op, read: credentials(c, pins), index: map[string]api.Object{"CephObjectGateway/rgw-default": *gateway}}
	d := cephInstall{storage: storage{runtime: rt, cluster: "store"}, local: local, resource: gateway}
	l := cephLayout{core: object{"version": "ceph-core-v1", "action": "cluster", "fsid": "fsid-1", "owner": "owner-1"}}
	u := l.unit("gateway", object{"name": "rgw-default", "authentication": object{"ldap": object{"bindSecretRef": "rgw-bind"}, "sts": object{"keySecretRef": "rgw-sts"}}})
	u.bindings["rgwLDAPBindPassword"] = secretLeaf{"rgw-bind", "token"}
	u.bindings["rgwSTSKey"] = secretLeaf{"rgw-sts", "token"}
	j := cephJob{layout: l, units: []nativeUnit{u}, keys: map[string][]byte{"knownHosts": []byte("known"), "sshKey0": []byte("key")}, pin: "pin"}
	r := engine.Record{Outcome: "done", Identity: "gateway-identity", Creator: "op", Attempt: 1, Request: "req", ApprovedPin: "pin", Receipts: []engine.Receipt{
		{Kind: "CephResource", Name: "CephObjectGateway/rgw-default", UID: "zone-id", Basis: "fsid-1"},
		{Kind: gatewayCredentialReceipt, Name: "rgwLDAPBindPassword", UID: "rgw-bind@" + recorded["rgw-bind"], Basis: "fsid-1"},
		{Kind: gatewayCredentialReceipt, Name: "rgwSTSKey", UID: "rgw-sts@" + recorded["rgw-sts"], Basis: "fsid-1"},
	}}
	return gatewayFixture{d, j, u, r, local}
}

func keyedHex(key, value string) string {
	raw, _ := hex.DecodeString(key)
	mac := hmac.New(sha256.New, raw)
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

// Proves: CEPH-RESOURCES-54, CEPH-RESOURCES-S18
func TestGatewayCredentialUnchangedPlansNoUpdate(t *testing.T) {
	f := newGatewayFixture(t, false)
	if pending := f.d.gatewayRenewals(f.unit, f.record); len(pending) != 0 {
		t.Fatal("an unchanged gateway Secret must plan no update", pending)
	}
	for _, receipt := range f.d.gatewayReceipts(f.unit, nil, "fsid-1") {
		if !slices.Contains(f.record.Receipts, receipt) {
			t.Fatal("an unchanged leaf moved its receipt", receipt)
		}
	}
	if stripped := withoutGatewayReceipts(f.record); len(stripped.Receipts) != 1 || len(f.record.Receipts) != 3 {
		t.Fatal("the identity receipts must stay apart from the credential receipts", stripped.Receipts)
	}
}

// Proves: CEPH-RESOURCES-54, CEPH-RESOURCES-S18
func TestGatewayCredentialRenewalPlansUpdate(t *testing.T) {
	f := newGatewayFixture(t, true)
	pending := f.d.gatewayRenewals(f.unit, f.record)
	if len(pending) != 2 {
		t.Fatal("both renewed leaves must be pending", pending)
	}
	o := gatewayRenewalObservation(f.record, "pin", "CephObjectGateway/rgw-default", pending)
	if o.State != "present" || o.Verified || !o.LiveDrift || o.Identity != f.record.Identity || !slices.Equal(o.Receipts, f.record.Receipts) {
		t.Fatal("a renewed Secret of a done gateway must plan an update and keep its proved versions", o)
	}
	if !strings.Contains(o.Note, "rgw-bind, rgw-sts") || strings.Contains(o.Note, "bind-") {
		t.Fatal("the note names the Secrets and never a value", o.Note)
	}
	interrupted := f.record
	interrupted.Outcome = "unknown"
	if o := gatewayRenewalObservation(interrupted, "pin", "CephObjectGateway/rgw-default", pending); o.State != "partial" || !o.Stopped || !o.RetrySafe || o.Pin != "pin" {
		t.Fatal("an interrupted gateway update must be retryable", o)
	}
	for _, receipt := range f.d.gatewayReceipts(f.unit, pending, "fsid-1") {
		if !slices.Contains(f.record.Receipts, receipt) {
			t.Fatal("a pending leaf must keep its proved version", receipt)
		}
	}

	f.local.state = "pinned"
	state, err := f.d.gatewayUpdate(t.Context(), f.j, f.unit, pending, "observe_update")
	if err != nil || state != "pinned" || !slices.Equal(f.local.books, []string{"storage/core_observe_update.yml"}) {
		t.Fatal(state, err, f.local.books)
	}
	var names []string
	for name := range f.local.material {
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"knownHosts", "rgwLDAPBindPassword", "rgwLDAPBindPasswordPinned", "rgwSTSKey", "rgwSTSKeyPinned", "rgwUpdateKey", "sshKey0"}) {
		t.Fatal(names)
	}
	m := f.local.material
	if m["rgwLDAPBindPassword"] != "bind-new" || m["rgwSTSKey"] != "AAAAbbbbCCCCdd02" || len(m["rgwUpdateKey"]) != 64 {
		t.Fatal("the worker holds the new value and a 32-byte key", m["rgwUpdateKey"])
	}
	if m["rgwLDAPBindPasswordPinned"] != keyedHex(m["rgwUpdateKey"], "bind-old") || m["rgwSTSKeyPinned"] != keyedHex(m["rgwUpdateKey"], "AAAAbbbbCCCCdd01") {
		t.Fatal("the previous version reaches the worker only as its keyed digest")
	}
	for name, value := range m {
		if strings.Contains(value, "bind-old") || strings.Contains(value, "AAAAbbbbCCCCdd01") {
			t.Fatal("the previous version reached the worker in", name)
		}
	}
	first := m["rgwUpdateKey"]

	if _, err = f.d.gatewayUpdate(t.Context(), f.j, f.unit, pending, "update"); err == nil {
		t.Fatal("an update that does not complete must fail the step")
	}
	f.local.state = "completed"
	if _, err = f.d.gatewayUpdate(t.Context(), f.j, f.unit, pending, "update"); err != nil || f.local.books[len(f.local.books)-1] != "storage/core_update.yml" {
		t.Fatal(err, f.local.books)
	}
	if f.local.material["rgwUpdateKey"] == first {
		t.Fatal("each attempt draws its own key")
	}
	for _, receipt := range f.d.gatewayReceipts(f.unit, nil, "fsid-1") {
		version, _ := strings.CutPrefix(receipt.UID, strings.Split(receipt.UID, "@")[0]+"@")
		if receipt.Kind != gatewayCredentialReceipt || f.d.op.SecretVersions[strings.Split(receipt.UID, "@")[0]] != version {
			t.Fatal("a proved update records the new version", receipt)
		}
	}
}

// Proves: CEPH-RESOURCES-54
func TestGatewayUpdateRefusesForeignEvidence(t *testing.T) {
	f := newGatewayFixture(t, true)
	pending := f.d.gatewayRenewals(f.unit, f.record)
	f.local.fsid = "fsid-2"
	if _, err := f.d.gatewayUpdate(t.Context(), f.j, f.unit, pending, "observe_update"); err == nil {
		t.Fatal("evidence of another cluster must refuse")
	}
	f.local.fsid, f.local.state = "fsid-1", "unknown"
	if _, err := f.d.gatewayUpdate(t.Context(), f.j, f.unit, pending, "observe_update"); err == nil {
		t.Fatal("an unknown update state must refuse")
	}
}

// Proves: CEPH-RESOURCES-54, CEPH-RESOURCES-S18
func TestGatewayCredentialNeedsNoServiceReview(t *testing.T) {
	gateway := func(name string) api.Object {
		return api.Object{Kind: api.CephObjectGateway, Metadata: api.Metadata{Name: name}, Spec: &api.CephObjectGatewaySpec{Authentication: &api.CephGatewayAuthentication{
			LDAP: &api.CephGatewayLDAP{BindPasswordRef: "rgw-bind"}, STS: &api.CephGatewaySTS{KeyRef: "rgw-sts"}}}}
	}
	objects := []api.Object{gateway("a"), gateway("b")}
	for _, name := range []string{"rgw-bind", "rgw-sts"} {
		if !gatewayCredentialOnly(objects, name, []string{"CephObjectGateway/a", "CephObjectGateway/b"}) {
			t.Fatal("a gateway credential changes in place on each gateway", name)
		}
	}
	if gatewayCredentialOnly(objects, "rgw-bind", []string{"CephObjectGateway/a", "AddonBinding/reader"}) || gatewayCredentialOnly(objects, "rgw-tls", []string{"CephObjectGateway/a"}) || gatewayCredentialOnly(objects, "rgw-bind", nil) {
		t.Fatal("a Secret that another consumer shares, or that no gateway binds as a credential, keeps the service review")
	}
}
