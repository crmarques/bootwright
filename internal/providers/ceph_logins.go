package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
)

const loginReceipt = "CephLogin"

type cephLogin struct {
	name, ref, part string
	unit            int
}

type loginRenewal struct {
	cephLogin
	priorRef, prior, next string
}

func (d cephInstall) cephLogins(j cephJob) []cephLogin {
	spec := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
	logins := []cephLogin{{"dashboard", spec.Access.Dashboard.AdminRef, "password", -1}}
	grafana := -1
	for i, u := range j.units {
		if b, ok := u.bindings["grafanaAdminPassword"]; ok && b.ref == spec.Access.GrafanaRef {
			grafana = i
		}
		if u.output != "monitoring" {
			continue
		}
		services, _ := u.request["service"].(object)["monitoring"].([]string)
		for _, service := range services {
			if service == "prometheus" || service == "alertmanager" {
				logins = append(logins, cephLogin{service, spec.Access.MonitoringRef, "password", i})
			}
		}
	}
	// A Prometheus change has cephadm reconfigure Grafana: Grafana goes last.
	if grafana >= 0 {
		logins = append(logins, cephLogin{"grafana", spec.Access.GrafanaRef, "token", grafana})
	}
	return logins
}

func recordedLogin(r engine.Record, name string) (string, string, bool) {
	for _, p := range r.Receipts {
		if p.Kind == loginReceipt && p.Name == name {
			ref, version, ok := strings.Cut(p.UID, "@")
			return ref, version, ok && ref != "" && version != ""
		}
	}
	return "", "", false
}

func (d cephInstall) loginKey(name, phase string) string {
	return "CephCluster/" + d.cluster + "/login/" + name + "/" + phase
}

func loginTarget(j cephJob, l loginRenewal) string {
	return digest([]string{textField(j.layout.core, "fsid"), l.name, l.priorRef, l.prior, l.ref, l.next})
}

// The receipts keep the version each login last proved. A login whose
// recorded version differs from the pinned one has a change pending until
// its completion marker names the pinned version.
func (d cephInstall) renewals(j cephJob, r engine.Record) ([]loginRenewal, error) {
	var pending []loginRenewal
	for _, l := range d.cephLogins(j) {
		ref, version, ok := recordedLogin(r, l.name)
		if !ok && r.Outcome == "done" {
			return nil, unverifiedCeph
		}
		next := d.op.SecretVersions[l.ref]
		if !ok || next == "" || ref == l.ref && version == next {
			continue
		}
		renewal := loginRenewal{l, ref, version, next}
		done, err := d.active.Outputs(d.loginKey(l.name, "done"), loginTarget(j, renewal))
		if err != nil {
			return nil, err
		}
		if string(done["version"]) != next {
			pending = append(pending, renewal)
		}
	}
	return pending, nil
}

func (d cephInstall) loginValue(ref, version, part string) ([]byte, error) {
	parts, _, err := credentials(d.active, clonePins(d.op.SecretVersions, ref, version))(ref, "")
	if err != nil {
		return nil, err
	}
	if len(parts[part]) == 0 {
		return nil, unverifiedCeph
	}
	return parts[part], nil
}

// While a change is pending the running login may hold either version.
func (d cephInstall) priorLogins(pending []loginRenewal) (map[string][]byte, error) {
	prior := map[string][]byte{}
	for _, l := range pending {
		if l.name == "grafana" {
			continue
		}
		value, err := d.loginValue(l.priorRef, l.prior, l.part)
		if err != nil {
			return nil, err
		}
		prior[l.name] = value
	}
	return prior, nil
}

func (d cephInstall) loginReceipts(j cephJob, pending []loginRenewal, fsid string) []engine.Receipt {
	var out []engine.Receipt
	for _, l := range d.cephLogins(j) {
		uid := l.ref + "@" + d.op.SecretVersions[l.ref]
		for _, p := range pending {
			if p.name == l.name {
				uid = p.priorRef + "@" + p.prior
			}
		}
		out = append(out, engine.Receipt{Kind: loginReceipt, Name: l.name, UID: uid, Basis: fsid})
	}
	return out
}

// A done cluster plans an update. A record whose update was interrupted
// repeats it: every change skips what already holds the new version.
func renewalObservation(o engine.Observation, r engine.Record, cluster string, pending []loginRenewal) engine.Observation {
	if r.Outcome != "done" {
		return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: o.Pin}
	}
	var names []string
	for _, l := range pending {
		names = append(names, l.name)
	}
	o.Verified, o.LiveDrift = false, true
	o.Note = "Set the renewed " + strings.Join(names, ", ") + " login of CephCluster/" + cluster
	return o
}

func acceptedLogin(data, current, prior []byte) bool {
	return bytes.Equal(data, current) || prior != nil && bytes.Equal(data, prior)
}

func incarnation(r engine.Record) string {
	for _, p := range r.Receipts {
		if p.Kind == "CephCluster" && p.Basis == r.Identity {
			return p.UID
		}
	}
	return ""
}

func (d cephInstall) renewLogins(ctx context.Context, j cephJob, r engine.Record, pending []loginRenewal) error {
	fsid := textField(j.layout.core, "fsid")
	native := incarnation(r)
	if fsid == "" || r.Identity != fsid || native == "" {
		return unverifiedCeph
	}
	for _, l := range pending {
		prior, err := d.loginValue(l.priorRef, l.prior, l.part)
		if err != nil {
			return err
		}
		next, err := d.loginValue(l.ref, l.next, l.part)
		if err != nil {
			return err
		}
		if !bytes.Equal(prior, next) {
			if err = d.renewLogin(ctx, j, l, native, prior, next); err != nil {
				return err
			}
		}
		if err = d.active.SaveOutputs(d.loginKey(l.name, "done"), loginTarget(j, l), map[string][]byte{"version": []byte(l.next)}); err != nil {
			return err
		}
	}
	return nil
}

// The guard is recorded before the first change, so a repeat after an
// interruption continues the same transition.
func (d cephInstall) renewLogin(ctx context.Context, j cephJob, l loginRenewal, native string, prior, next []byte) error {
	req := j.layout.core
	if l.unit >= 0 {
		req = j.units[l.unit].request
	}
	values := object{"login": l.name, "incarnation": native}
	parts := maps.Clone(j.keys)
	var guard any = object{"fsid": textField(j.layout.core, "fsid"), "incarnation": native, "login": l.name}
	if l.name != "grafana" {
		key, id := d.loginKey(l.name, "guard"), loginTarget(j, l)
		saved, err := d.active.Outputs(key, id)
		if err != nil {
			return err
		}
		if len(saved["guard"]) == 0 {
			data, err := d.loginRun(ctx, req, "prepare", values, parts)
			if err != nil {
				return err
			}
			defer clear(data)
			var prepared map[string]json.RawMessage
			if json.Unmarshal(data, &prepared) != nil || len(prepared["guard"]) == 0 {
				return unverifiedCeph
			}
			saved = map[string][]byte{"guard": prepared["guard"]}
			if err = d.active.SaveOutputs(key, id, saved); err != nil {
				return err
			}
		}
		if json.Unmarshal(saved["guard"], &guard) != nil {
			return unverifiedCeph
		}
	}
	candidate := object{"guard": guard, "password": string(next)}
	switch l.name {
	case "dashboard":
	case "grafana":
		candidate["user"] = "admin"
		parts["grafanaAdminPassword"] = prior
	default:
		candidate["user"] = "admin"
		candidate["active"] = object{"user": "admin", "password": string(prior)}
	}
	update, err := json.Marshal(candidate)
	if err != nil {
		return err
	}
	defer clear(update)
	parts["update"] = update
	_, err = d.loginRun(ctx, req, "update", values, parts)
	return err
}

func (d cephInstall) loginRun(ctx context.Context, req object, verb string, values object, parts map[string][]byte) ([]byte, error) {
	paths, cleanup, err := runner.Lend(parts)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	dir := filepath.Dir(paths["knownHosts"])
	hash := digest(req)
	vars := object{"bootwright_ceph_request": req, "bootwright_ceph_material": paths, "bootwright_ceph_digest": hash, "bootwright_ceph_values": values, "bootwright_run_scratch": dir}
	file := filepath.Join(dir, "guard")
	book := "storage/admin_update_credentials.yml"
	if verb == "prepare" {
		book = "storage/admin_prepare_credentials.yml"
		vars["bootwright_ceph_output"] = object{"guard": file}
	}
	play, err := runner.BookFor(book)
	if err != nil {
		return nil, err
	}
	raw, err := d.local.Local(ctx, play, vars)
	if err != nil {
		return nil, err
	}
	var result struct {
		Evidence struct {
			Proved  bool
			Request string
		}
	}
	if json.Unmarshal(raw, &result) != nil || !result.Evidence.Proved || result.Evidence.Request != hash {
		return nil, unverifiedCeph
	}
	if verb != "prepare" {
		return nil, nil
	}
	return producedFile(file)
}

func producedFile(file string) ([]byte, error) {
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > 65536 || st.Mode().Perm()&0077 != 0 {
		return nil, unverifiedCeph
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, unverifiedCeph
	}
	return data, nil
}
