package providers

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
)

const (
	gatewayCredentialReceipt = "CephGatewayCredential"
	gatewayUpdateEvidence    = "ceph-gateway-update-evidence-v1"
	gatewayUpdateKey         = "rgwUpdateKey"
)

var gatewayAuthVariables = []string{"rgwLDAPBindPassword", "rgwLDAPCABundle", "rgwSTSKey"}

type gatewayLeaf struct{ variable, ref, part string }

type gatewayRenewal struct {
	gatewayLeaf
	priorRef, prior, next string
}

func gatewayLeaves(u nativeUnit) []gatewayLeaf {
	if u.request["action"] != "gateway" {
		return nil
	}
	var out []gatewayLeaf
	for _, v := range gatewayAuthVariables {
		if b, ok := u.bindings[v]; ok {
			out = append(out, gatewayLeaf{v, b.ref, b.part})
		}
	}
	return out
}

func (d cephInstall) gatewayUnit(j cephJob) (nativeUnit, bool) {
	if d.resource == nil || len(j.units) != 1 {
		return nativeUnit{}, false
	}
	if _, ok := d.resource.Spec.(*api.CephObjectGatewaySpec); !ok {
		return nativeUnit{}, false
	}
	return j.units[0], len(gatewayLeaves(j.units[0])) > 0
}

// CEPH-RESOURCES-54: the receipts keep the version each leaf last proved.
// A leaf without a receipt was proved by the apply that created it.
func (d cephInstall) gatewayRenewals(u nativeUnit, r engine.Record) []gatewayRenewal {
	var pending []gatewayRenewal
	for _, l := range gatewayLeaves(u) {
		next := d.op.SecretVersions[l.ref]
		for _, p := range r.Receipts {
			if p.Kind != gatewayCredentialReceipt || p.Name != l.variable {
				continue
			}
			ref, version, ok := strings.Cut(p.UID, "@")
			if ok && ref != "" && version != "" && next != "" && (ref != l.ref || version != next) {
				pending = append(pending, gatewayRenewal{l, ref, version, next})
			}
		}
	}
	return pending
}

func (d cephInstall) gatewayReceipts(u nativeUnit, pending []gatewayRenewal, fsid string) []engine.Receipt {
	var out []engine.Receipt
	for _, l := range gatewayLeaves(u) {
		uid := l.ref + "@" + d.op.SecretVersions[l.ref]
		for _, p := range pending {
			if p.variable == l.variable {
				uid = p.priorRef + "@" + p.prior
			}
		}
		out = append(out, engine.Receipt{Kind: gatewayCredentialReceipt, Name: l.variable, UID: uid, Basis: fsid})
	}
	return out
}

func withoutGatewayReceipts(r engine.Record) engine.Record {
	r.Receipts = slices.DeleteFunc(slices.Clone(r.Receipts), func(p engine.Receipt) bool { return p.Kind == gatewayCredentialReceipt })
	return r
}

// The previous version reaches the worker only as a keyed digest under a
// key drawn for this attempt.
func (d cephInstall) gatewayUpdateParts(j cephJob, u nativeUnit, pending []gatewayRenewal) (map[string][]byte, error) {
	parts, err := d.unitSecrets(u)
	if err != nil {
		return nil, err
	}
	maps.Copy(parts, j.keys)
	key := make([]byte, sha256.Size)
	defer clear(key)
	if _, err = rand.Read(key); err != nil {
		return nil, err
	}
	parts[gatewayUpdateKey] = []byte(hex.EncodeToString(key))
	for _, l := range gatewayLeaves(u) {
		prior := parts[l.variable]
		for _, p := range pending {
			if p.variable != l.variable {
				continue
			}
			if prior, err = d.loginValue(p.priorRef, p.prior, l.part); err != nil {
				return nil, err
			}
		}
		mac := hmac.New(sha256.New, key)
		mac.Write(prior)
		parts[l.variable+"Pinned"] = []byte(hex.EncodeToString(mac.Sum(nil)))
	}
	return parts, nil
}

func (d cephInstall) gatewayUpdate(ctx context.Context, j cephJob, u nativeUnit, pending []gatewayRenewal, verb string) (string, error) {
	parts, err := d.gatewayUpdateParts(j, u, pending)
	if err != nil {
		return "", err
	}
	defer clear(parts[gatewayUpdateKey])
	paths, cleanup, err := runner.Lend(parts)
	if err != nil {
		return "", err
	}
	defer cleanup()
	book := "storage/core_update.yml"
	if verb == "observe_update" {
		book = "storage/core_observe_update.yml"
	}
	play, err := runner.BookFor(book)
	if err != nil {
		return "", err
	}
	req := u.request
	hash := digest(req)
	vars := object{"bootwright_ceph_request": req, "bootwright_ceph_material": paths, "bootwright_ceph_digest": hash, "bootwright_run_scratch": filepath.Dir(paths["knownHosts"])}
	raw, err := d.local.Local(ctx, play, vars)
	if err != nil {
		return "", err
	}
	var result struct {
		Evidence struct {
			Version, Request, Owner, FSID, Gateway, State string
			Daemons                                       *int
		}
	}
	if json.Unmarshal(raw, &result) != nil {
		return "", unverifiedCeph
	}
	e := result.Evidence
	body, _ := req["gateway"].(object)
	if e.Version != gatewayUpdateEvidence || e.Request != hash || e.Owner != textField(req, "owner") || e.FSID != textField(req, "fsid") || e.FSID == "" || e.Gateway != textField(body, "name") || e.Daemons == nil || *e.Daemons < 0 {
		return "", unverifiedCeph
	}
	switch e.State {
	case "completed", "pinned", "partial":
	default:
		return "", unverifiedCeph
	}
	if verb == "update" && e.State != "completed" {
		return "", unverifiedCeph
	}
	return e.State, nil
}

// A done gateway plans an update; an interrupted update repeats.
func gatewayRenewalObservation(r engine.Record, pin, id string, pending []gatewayRenewal) engine.Observation {
	if r.Outcome != "done" {
		return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: pin}
	}
	var refs []string
	for _, p := range pending {
		refs = append(refs, p.ref)
	}
	slices.Sort(refs)
	return engine.Observation{State: "present", LiveDrift: true, Identity: r.Identity, Pin: pin, Receipts: r.Receipts,
		Note: "Set the renewed Secret " + strings.Join(slices.Compact(refs), ", ") + " on " + id}
}

// CEPH-RESOURCES-54: each gateway that binds the Secret as its bind
// password or STS key changes its own running value.
func gatewayCredentialOnly(objects []api.Object, name string, consumers []string) bool {
	if len(consumers) == 0 {
		return false
	}
	for _, id := range consumers {
		bound := false
		for _, o := range objects {
			spec, ok := o.Spec.(*api.CephObjectGatewaySpec)
			if !ok || o.Identity() != id || spec.Authentication == nil {
				continue
			}
			a := spec.Authentication
			bound = a.LDAP != nil && a.LDAP.BindPasswordRef == name || a.STS != nil && a.STS.KeyRef == name
		}
		if !bound {
			return false
		}
	}
	return true
}
