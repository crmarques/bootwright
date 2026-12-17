package providers

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
)

const signOnReceipt = "CephSignOn"

func unitType(u nativeUnit) string {
	service, _ := u.request["service"].(object)
	return textField(service, "type")
}

func (j cephJob) unitOf(kind string) int {
	return slices.IndexFunc(j.units, func(u nativeUnit) bool { return unitType(u) == kind })
}

func recordedSignOn(r engine.Record) (engine.Receipt, bool) {
	at := slices.IndexFunc(r.Receipts, func(p engine.Receipt) bool { return p.Kind == signOnReceipt })
	if at < 0 {
		return engine.Receipt{}, false
	}
	return r.Receipts[at], true
}

// CEPH-95: the units of the same job without its sign-on, one candidate per
// value the gateway document may have held for enable_auth before.
func (j cephJob) unsigned(pin string) ([]nativeUnit, bool) {
	sign, gateway := j.unitOf("oauth2-proxy"), j.unitOf("mgmt-gateway")
	if sign < 0 || gateway < 0 {
		return nil, false
	}
	for _, auth := range []any{nil, false, true} {
		units := slices.Clone(j.units)
		units = slices.Delete(units, sign, sign+1)
		at := slices.IndexFunc(units, func(u nativeUnit) bool { return unitType(u) == "mgmt-gateway" })
		units[at] = withoutSignOn(units[at], auth)
		pinned := []any{withoutSlot(j.layout.core)}
		for i, u := range units {
			units[i].request = withoutSlot(u.request)
			pinned = append(pinned, units[i].request)
		}
		if digest(pinned) == pin {
			return units, true
		}
	}
	return nil, false
}

// CEPH-95: a declared sign-on lists oauth2-proxy among the delegated
// services of every request that carries the cluster; a request frozen
// before the sign-on lacks only that entry.
func withoutSlot(req object) object {
	req = maps.Clone(req)
	for _, key := range []string{"", "scope", "cluster"} {
		holder := req
		if key != "" {
			inner, ok := req[key].(object)
			if !ok {
				continue
			}
			holder = maps.Clone(inner)
			req[key] = holder
		}
		listed, ok := holder["delegated"].([]object)
		if !ok {
			continue
		}
		listed = slices.DeleteFunc(slices.Clone(listed), func(e object) bool { return e["name"] == "oauth2-proxy" })
		if len(listed) == 0 {
			delete(holder, "delegated")
		} else {
			holder["delegated"] = listed
		}
	}
	return req
}

// The pin a dependent object recorded before the cluster's sign-on was
// added, when nothing else of it moved.
func (j cephJob) slotless() string {
	if _, ok := j.layout.delegated["oauth2-proxy"]; !ok {
		return ""
	}
	pinned := []any{withoutSlot(j.layout.core)}
	for _, u := range j.units {
		pinned = append(pinned, withoutSlot(u.request))
	}
	return digest(pinned)
}

func withoutSignOn(u nativeUnit, auth any) nativeUnit {
	req := maps.Clone(u.request)
	body := maps.Clone(req["service"].(object))
	delete(body, "endpoint")
	docs := slices.Clone(body["documents"].([]object))
	for i, doc := range docs {
		if doc["service_type"] != "mgmt-gateway" {
			continue
		}
		doc = maps.Clone(doc)
		spec, _ := doc["spec"].(object)
		spec = maps.Clone(spec)
		if spec == nil {
			spec = object{}
		}
		if auth == nil {
			delete(spec, "enable_auth")
		} else {
			spec["enable_auth"] = auth
		}
		if len(spec) == 0 {
			delete(doc, "spec")
		} else {
			doc["spec"] = spec
		}
		docs[i] = doc
	}
	body["documents"] = docs
	req["service"] = body
	return nativeUnit{request: req, bindings: u.bindings, output: u.output}
}

// A cluster that applied before its sign-on was declared applies the
// gateway again, then the sign-on. Each repeat applies the same requests.
func (d cephInstall) addSignOn(ctx context.Context, j cephJob) error {
	for _, kind := range []string{"mgmt-gateway", "oauth2-proxy"} {
		if _, err := d.runUnit(ctx, j, j.units[j.unitOf(kind)], "apply"); err != nil {
			return err
		}
	}
	return nil
}

const suspensionEvidence = "ceph-signon-suspension-v1"

// The receipt names the sign-on's state and its cycle; a resume starts the
// next cycle, so each suspension records its own baseline.
type signOnState struct {
	suspended bool
	cycle     int
}

func (s signOnState) receipt(fsid, cluster string) engine.Receipt {
	state := "active"
	if s.suspended {
		state = "suspended"
	}
	return engine.Receipt{Kind: signOnReceipt, Name: cluster, UID: state + "/" + strconv.Itoa(s.cycle), Basis: fsid}
}

func signOnOf(r engine.Record) (signOnState, bool) {
	p, ok := recordedSignOn(r)
	if !ok {
		return signOnState{}, false
	}
	state, n, _ := strings.Cut(p.UID, "/")
	cycle, err := strconv.Atoi(n)
	if err != nil || cycle < 1 || state != "active" && state != "suspended" {
		return signOnState{}, false
	}
	return signOnState{suspended: state == "suspended", cycle: cycle}, true
}

func (d cephInstall) signOnSuspended() bool {
	o := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec).Access.Dashboard.OIDC
	return o != nil && o.Suspended != nil && *o.Suspended
}

func incarnationOf(r engine.Record) string {
	at := slices.IndexFunc(r.Receipts, func(p engine.Receipt) bool { return p.Kind == "CephCluster" })
	if at < 0 {
		return ""
	}
	return r.Receipts[at].UID
}

// CEPH-95, CEPH-97, CEPH-98: what Act changes in the sign-on of a built
// cluster.
func (d cephInstall) signOnAction(j cephJob, r engine.Record) string {
	if j.unitOf("oauth2-proxy") < 0 {
		return ""
	}
	state, ok := signOnOf(r)
	switch want := d.signOnSuspended(); {
	case !ok:
		return "add"
	case want:
		return "suspend"
	case state.suspended:
		return "resume"
	}
	return ""
}

func (d cephInstall) changeSignOn(ctx context.Context, j cephJob, r engine.Record, next string) error {
	state, _ := signOnOf(r)
	switch next {
	case "add":
		e, err := d.runUnit(ctx, j, j.units[j.unitOf("oauth2-proxy")], "observe")
		if err != nil || !readyCeph(e) {
			if err = d.addSignOn(ctx, j); err != nil {
				return err
			}
		}
		if !d.signOnSuspended() {
			return nil
		}
		state.cycle = 1
	case "suspend":
	case "resume":
		u := j.units[j.unitOf("oauth2-proxy")]
		parts, err := d.unitSecrets(u)
		if err != nil {
			return err
		}
		maps.Copy(parts, j.keys)
		_, err = d.cephPlay(ctx, u.request, "storage/signon_resume.yml", "apply", parts, u.output)
		return err
	default:
		return nil
	}
	return d.suspendSignOn(ctx, j, incarnationOf(r), state.cycle)
}

// CEPH-97: the baseline is read once per cycle before any effect and kept,
// so a repeat after an interruption proves against the same before-state.
func (d cephInstall) suspendSignOn(ctx context.Context, j cephJob, incarnation string, cycle int) error {
	if incarnation == "" || cycle < 1 {
		return unverifiedCeph
	}
	key := "CephCluster/" + d.cluster + "/signon/baseline"
	id := digest([]string{textField(j.layout.core, "fsid"), incarnation, strconv.Itoa(cycle)})
	saved, err := d.active.Outputs(key, id)
	if err != nil {
		return err
	}
	if len(saved["baseline"]) == 0 {
		e, err := d.suspension(ctx, j, "storage/signon_suspend_prepare.yml", object{}, "prepared")
		if err != nil {
			return err
		}
		data, err := json.Marshal(object{"baseline": e["baseline"]})
		if err != nil {
			return err
		}
		saved = map[string][]byte{"baseline": data}
		if err = d.active.SaveOutputs(key, id, saved); err != nil {
			return err
		}
	}
	_, err = d.suspension(ctx, j, "storage/signon_suspend.yml", object{"signOnBaseline": string(saved["baseline"])}, "suspended")
	return err
}

// The suspension never lends a sign-on Secret: only the SSH material that
// reaches the bootstrap Machine.
func (d cephInstall) suspension(ctx context.Context, j cephJob, book string, values object, state string) (object, error) {
	u := j.units[j.unitOf("oauth2-proxy")]
	parts := maps.Clone(j.keys)
	maps.DeleteFunc(parts, func(name string, _ []byte) bool { return name != "knownHosts" && !strings.HasPrefix(name, "sshKey") })
	paths, cleanup, err := runner.Lend(parts)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	hash := digest(u.request)
	vars := object{"bootwright_ceph_request": u.request, "bootwright_ceph_material": paths, "bootwright_ceph_digest": hash, "bootwright_ceph_values": values, "bootwright_run_scratch": filepath.Dir(paths["knownHosts"])}
	play, err := runner.BookFor(book)
	if err != nil {
		return nil, err
	}
	raw, err := d.local.Local(ctx, play, vars)
	if err != nil {
		return nil, err
	}
	var result struct{ Evidence object }
	if json.Unmarshal(raw, &result) != nil {
		return nil, unverifiedCeph
	}
	e := result.Evidence
	if e["version"] != suspensionEvidence || e["request"] != hash || e["state"] != state {
		return nil, unverifiedCeph
	}
	return e, nil
}

type signOnReading struct {
	receipt *engine.Receipt
	drift   string
	partial bool
}

// CEPH-97, CEPH-98, CEPH-99: a built cluster whose sign-on must change state
// keeps its receipt and plans the change without reading the proxy.
func (d cephInstall) observeSignOn(ctx context.Context, j cephJob, r engine.Record, fsid string, changing bool) (signOnReading, error) {
	state, signed := signOnOf(r)
	want, done := d.signOnSuspended(), r.Outcome == "done"
	prior := state.receipt(fsid, d.cluster)
	subject := "the dashboard sign-on of CephCluster/" + d.cluster
	switch {
	case want && (!done || signed && state.suspended):
		clean, err := d.observeSuspended(ctx, j)
		switch {
		case err != nil:
			return signOnReading{}, err
		case !clean && done:
			return signOnReading{receipt: &prior, drift: "Suspend " + subject + " again: its oauth2-proxy or single sign-on came back"}, nil
		case !clean:
			return signOnReading{partial: true}, nil
		}
		next := signOnState{suspended: true, cycle: max(state.cycle, 1)}.receipt(fsid, d.cluster)
		return signOnReading{receipt: &next}, nil
	case want && done && signed:
		return signOnReading{receipt: &prior, drift: "Suspend " + subject}, nil
	case !want && done && signed && state.suspended:
		return signOnReading{receipt: &prior, drift: "Resume " + subject}, nil
	}
	e, err := d.runUnit(ctx, j, j.units[j.unitOf("oauth2-proxy")], "observe")
	if err == nil && !readyCeph(e) && changing && !done {
		return signOnReading{partial: true}, nil
	}
	if err != nil || !readyCeph(e) {
		return signOnReading{}, unverifiedCeph
	}
	next := signOnState{cycle: 1}
	if signed {
		next.cycle = state.cycle
		if state.suspended {
			next.cycle++
		}
	}
	active := next.receipt(fsid, d.cluster)
	return signOnReading{receipt: &active}, nil
}

// CEPH-99: a suspended sign-on is read without its identity provider.
func (d cephInstall) observeSuspended(ctx context.Context, j cephJob) (bool, error) {
	_, err := d.suspension(ctx, j, "storage/core_observe.yml", object{"signOn": "suspended"}, "suspended")
	var play *runner.PlayError
	if errors.As(err, &play) && play.Reason.Equal("sign-on-suspension-drift") {
		return false, nil
	}
	return err == nil, err
}
