package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

func (d cephInstall) cephRun(ctx context.Context, req object, verb string, parts map[string][]byte, output string) (object, error) {
	book := "storage/core_"
	if req["version"] == "ceph-smb-v1" {
		book = "storage/smb_"
	} else if req["version"] == "ceph-host-v1" {
		book = "storage/host_"
	}
	return d.cephPlay(ctx, req, book+verb+".yml", verb, parts, output)
}

func (d cephInstall) cephPlay(ctx context.Context, req object, book, verb string, parts map[string][]byte, output string) (object, error) {
	paths, cleanup, err := runner.Lend(parts)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	dir := filepath.Dir(paths["knownHosts"])
	prefix := "bootwright_ceph_"
	scope := req
	if req["version"] == "ceph-smb-v1" {
		prefix = "bootwright_ceph_smb_"
		scope = req["scope"].(object)
	} else if req["version"] == "ceph-host-v1" {
		prefix = "bootwright_ceph_host_"
		scope = req["cluster"].(object)
	}
	hash := digest(req)
	vars := object{prefix + "request": req, prefix + "material": paths, prefix + "digest": hash, "bootwright_run_scratch": dir}
	file := filepath.Join(dir, "produced")
	if output != "" {
		vars[prefix+"output"] = object{output: file}
	}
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
	if e["request"] != hash || e["fsid"] != scope["fsid"] || e["owner"] != scope["owner"] || e["action"] != req["action"] || e["host"] != req["host"] {
		return nil, unverifiedCeph
	}
	if req["version"] == "ceph-smb-v1" {
		expected := textField(req, "resourceType") + "."
		if req["resourceType"] == "ceph.smb.share" {
			expected += textField(req, "native.cluster_id") + "."
		}
		expected += textField(req, "id")
		if e["version"] != "ceph-smb-evidence-v1" || e["ready"] == true && e["resource"] != expected {
			return nil, unverifiedCeph
		}
		if e["ready"] == true {
			e["resource"] = object{"id": expected}
		}
	}
	if verb == "apply" && e["ready"] != true {
		return nil, unverifiedCeph
	}
	if e["ready"] == true && output != "" {
		data, err := producedFile(file)
		if err != nil {
			return nil, err
		}
		defer clear(data)
		switch output {
		case "client":
			if err = d.clientOutput(req, verb, data); err != nil {
				return nil, err
			}
		case "dashboard":
			if !acceptedLogin(data, parts["dashboardPassword"], d.prior["dashboard"]) {
				return nil, unverifiedCeph
			}
		case "monitoring":
			var logins map[string]struct{ User, Password string }
			if json.Unmarshal(data, &logins) != nil || len(logins) == 0 {
				return nil, unverifiedCeph
			}
			for service, v := range logins {
				if v.User != "admin" || !acceptedLogin([]byte(v.Password), parts["monitoringPassword"], d.prior[service]) {
					return nil, unverifiedCeph
				}
			}
		default:
			return nil, unverifiedCeph
		}
	}
	return e, nil
}

func (d cephInstall) runCore(ctx context.Context, j cephJob, verb string) (object, error) {
	parts := maps.Clone(j.keys)
	maps.Copy(parts, j.cluster)
	return d.cephRun(ctx, j.layout.core, verb, parts, "dashboard")
}
func (d cephInstall) runUnit(ctx context.Context, j cephJob, u nativeUnit, verb string) (object, error) {
	parts, err := d.unitSecrets(u)
	if err != nil {
		return nil, err
	}
	maps.Copy(parts, j.keys)
	if u.request["version"] == "ceph-smb-v1" && verb == "observe" {
		maps.DeleteFunc(parts, func(name string, _ []byte) bool { return name != "knownHosts" && !strings.HasPrefix(name, "sshKey") })
	}
	return d.cephRun(ctx, u.request, verb, parts, u.output)
}

func (d cephInstall) runHosts(ctx context.Context, j cephJob, verb string, listeners map[string]object) (map[string]bool, bool, error) {
	narrowed, profiles := map[string]bool{}, false
	for _, host := range j.layout.core["hosts"].([]object) {
		name := textField(host, "name")
		parts := maps.Clone(j.keys)
		if verb == "apply" {
			maps.Copy(parts, j.packages)
		}
		proof, err := d.cephRun(ctx, listenerRequest(j, name, listeners), verb, parts, "")
		if err != nil {
			return nil, false, err
		}
		if proof["ready"] != true || proof["image"] != j.layout.core["image"] || proof["removed"] != false || proof["route"] != true {
			return nil, false, unverifiedCeph
		}
		held, ok := proof["listeners"].(bool)
		if _, planned := listeners[name]; planned != ok || verb == "apply" && ok && !held {
			return nil, false, unverifiedCeph
		}
		if ok {
			narrowed[name] = held
		}
		profiles = profiles || proof["profilePending"] == true
	}
	return narrowed, profiles, nil
}

func (d cephInstall) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	j, err := d.prepare(ctx, s)
	if err != nil {
		return err
	}
	narrowed := false
	if d.resource == nil && r.Identity != "" && d.narrowingPending(ctx, j, r) {
		if j.pin != r.ApprovedPin || attempt(r) == "" {
			return unverifiedCeph
		}
		if err = d.narrowSessions(ctx, j); err != nil {
			return err
		}
		narrowed = true
	}
	if d.resource == nil && r.Identity != "" {
		pending, err := d.renewals(j, r)
		if err != nil {
			return err
		}
		next := d.signOnAction(j, r)
		if len(pending) > 0 || next != "" {
			if j.pin != r.ApprovedPin || attempt(r) == "" {
				return unverifiedCeph
			}
			if len(pending) > 0 {
				if err = d.renewLogins(ctx, j, r, pending); err != nil {
					return err
				}
			}
			if err = d.changeSignOn(ctx, j, r, next); err != nil {
				return err
			}
			return d.narrowListeners(ctx, j, r)
		}
	}
	if narrowed {
		return d.narrowListeners(ctx, j, r)
	}
	if u, ok := d.gatewayUnit(j); ok && r.Identity != "" {
		if pending := d.gatewayRenewals(u, r); len(pending) > 0 {
			if j.pin != r.ApprovedPin || attempt(r) == "" {
				return unverifiedCeph
			}
			_, err = d.gatewayUpdate(ctx, j, u, pending, "update")
			return err
		}
	}
	change := j.objectChange()
	if d.resource == nil && r.Identity != "" && j.pin == r.ApprovedPin && attempt(r) != "" && r.Attempt != 1 && change.member == "" && !(r.Continuation == "resume-owned" && r.StopRequired) {
		if listeners, _, err := d.listenerPlan(j, r, false); err != nil || len(listeners) > 0 {
			return d.narrowListeners(ctx, j, r)
		}
	}
	if j.pin != r.ApprovedPin || attempt(r) == "" || r.Attempt != 1 && change.member == "" && !(d.resource == nil && r.Continuation == "resume-owned" && r.StopRequired) || change.authorize(j, r) != nil {
		return unverifiedCeph
	}
	var built object
	if d.resource == nil {
		listeners, _, err := d.listenerPlan(j, r, false)
		if err != nil {
			return err
		}
		if _, _, err = d.runHosts(ctx, j, "apply", listeners); err != nil {
			return err
		}
		if built, err = d.runCore(ctx, j, "apply"); err != nil {
			return err
		}
	}
	for _, unit := range j.units {
		if _, err = d.runUnit(ctx, j, unit, "apply"); err != nil {
			return err
		}
	}
	if d.resource == nil && j.unitOf("oauth2-proxy") >= 0 && d.signOnSuspended() {
		return d.suspendSignOn(ctx, j, textField(built, "incarnation"), 1)
	}
	return nil
}

func (d cephInstall) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	if s.Action == "destroy" {
		return d.retireCeph(ctx, s, r, false)
	}
	return d.observeCeph(ctx, s, r)
}
func (d cephInstall) observeCeph(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var none engine.Observation
	j, err := d.prepare(ctx, s)
	if err != nil {
		return none, err
	}
	change := j.objectChange()
	// A core job can cross a pin only for a new verified image. A
	// dependent unit must still prove its exact native identity below.
	rotated := d.resource != nil || slices.ContainsFunc(r.Receipts, func(prior engine.Receipt) bool {
		return prior.Kind == "CephImage" && prior.Basis == r.Identity && prior.UID != j.upgrade
	})
	advance := rotated && j.upgrade != "" && r.Outcome == "done" && r.Request == s.Request && r.Immutable == s.Immutable && r.ApprovedPin != j.pin
	units, adding := j.units, false
	if d.resource == nil && r.Outcome == "done" && r.ApprovedPin != j.pin && !advance {
		units, adding = j.unsigned(r.ApprovedPin)
		if !adding {
			units = j.units
		}
	}
	if d.resource == nil {
		if o, err := d.fixedChange(r); err != nil {
			return o, err
		}
	}
	slotted := d.resource != nil && r.ApprovedPin != "" && r.ApprovedPin != j.pin && r.ApprovedPin == j.slotless()
	if r.ApprovedPin != "" && r.ApprovedPin != j.pin && !advance && !adding && !slotted && !(r.Outcome == "done" && change.prior(r) && change.previous(r) != change.config.UID) {
		return none, movedPin(d.resource == nil, r, s)
	}
	if change.prior(r) {
		if err = change.allowed(r); err != nil {
			return none, err
		}
	}
	var live object
	var pending []loginRenewal
	if d.resource == nil {
		if pending, err = d.renewals(j, r); err != nil {
			return none, err
		}
		if d.prior, err = d.priorLogins(pending); err != nil {
			return none, err
		}
		live, err = d.runCore(ctx, j, "observe")
	} else {
		for _, unit := range j.units[:len(j.units)-1] {
			prerequisite, e := d.runUnit(ctx, j, unit, "observe")
			if e != nil {
				return none, e
			}
			if prerequisite["exists"] == false && prerequisite["partial"] == false && prerequisite["removed"] == false && r.Creator == "" {
				return engine.Observation{State: "absent", Stopped: true, Pin: j.pin}, nil
			}
			if prerequisite["owned"] != true || !readyCeph(prerequisite) {
				return none, unverifiedCeph
			}
		}
		if u, ok := d.gatewayUnit(j); ok && r.Identity != "" && r.Creator != "" {
			if pending := d.gatewayRenewals(u, r); len(pending) > 0 {
				state, e := d.gatewayUpdate(ctx, j, u, pending, "observe_update")
				if e != nil {
					return none, e
				}
				if state != "completed" {
					return gatewayRenewalObservation(r, j.pin, s.Object, pending), nil
				}
			}
		}
		live, err = d.runUnit(ctx, j, j.units[len(j.units)-1], "observe")
	}
	if err != nil {
		return none, err
	}
	if live["exists"] == false && live["partial"] == false && live["ready"] == false && live["removed"] == false {
		if r.Creator != "" || d.resource == nil && live["owned"] != false {
			return none, unverifiedCeph
		}
		return engine.Observation{State: "absent", Stopped: true, Pin: j.pin}, nil
	}
	if live["owned"] != true || r.Creator == "" {
		return engine.Observation{State: "foreign"}, nil
	}
	if d.resource == nil && resumableCeph(live, r, j.pin, s.Request) {
		return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: j.pin, Continuation: "resume-owned"}, nil
	}
	if change.pending(live, r, j.pin) {
		return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: j.pin}, nil
	}
	if !readyCeph(live) {
		return none, unverifiedCeph
	}
	fsid := textField(live, "fsid")
	result := engine.Observation{State: "present", Verified: true, Identity: fsid, Pin: j.pin, Advanced: advance}
	if d.resource != nil {
		var o engine.Observation
		if change.member != "" {
			o, err = change.observe(s.Object, live, result, r)
		} else if u, ok := d.gatewayUnit(j); ok {
			o, err = resourceEvidence(s.Object, live, result, withoutGatewayReceipts(r))
			if err == nil && o.State == "present" {
				o.Receipts = append(o.Receipts, d.gatewayReceipts(u, nil, fsid)...)
			}
		} else {
			o, err = resourceEvidence(s.Object, live, result, r)
		}
		if err == nil && o.State == "present" {
			o.Access = d.resourceAccess(j, live)
		}
		return o, err
	}
	if textField(live, "incarnation") == "" || pathValue(live, "dashboard.reachable") != true {
		return none, unverifiedCeph
	}
	listeners, wants, err := d.listenerPlan(j, r, false)
	if err != nil {
		return none, err
	}
	if d.retiring {
		listeners = nil
	}
	narrowed, profiles, err := d.runHosts(ctx, j, "observe", listeners)
	if err != nil {
		return none, err
	}
	var gateway object
	state, signed := signOnOf(r)
	adding = adding || r.Identity != "" && r.Outcome != "done" && !signed && j.unitOf("oauth2-proxy") >= 0
	changing := adding || r.Outcome != "done" && signed && state.suspended
	for _, unit := range units {
		kind := unitType(unit)
		if kind == "oauth2-proxy" {
			continue
		}
		e, err := d.runUnit(ctx, j, unit, "observe")
		if err == nil && !readyCeph(e) && changing && r.Outcome != "done" && kind == "mgmt-gateway" {
			return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: j.pin}, nil
		}
		if err != nil || !readyCeph(e) {
			return none, unverifiedCeph
		}
		if kind == "mgmt-gateway" {
			gateway = e
		}
	}
	var signOn signOnReading
	if j.unitOf("oauth2-proxy") >= 0 && !(adding && r.Outcome == "done") {
		if signOn, err = d.observeSignOn(ctx, j, r, fsid, changing); err != nil {
			return none, err
		}
		if signOn.partial {
			return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: j.pin}, nil
		}
	}
	result.Access = d.clusterAccess(j.layout, live, gateway)
	result.Receipts, err = d.roster(ctx, j, live, r.Receipts)
	if err != nil {
		return none, err
	}
	for _, prior := range r.Receipts {
		if prior.Kind == loginReceipt || prior.Kind == signOnReceipt || prior.Kind == fixedReceipt || prior.Kind == listenerReceipt || advance && (prior.Kind == "CephImage" || prior.Kind == "CephRelease") && prior.Basis == fsid {
			continue
		}
		if prior.Kind == "CephAuxiliary" && strings.HasPrefix(prior.Name, "oauth2-proxy.") {
			continue
		}
		if !slices.Contains(result.Receipts, prior) {
			return engine.Observation{State: "foreign"}, nil
		}
	}
	result.Receipts = append(result.Receipts, d.loginReceipts(j, pending, fsid)...)
	result.Receipts = append(result.Receipts, d.fixedReceipts(fsid)...)
	if signOn.receipt != nil {
		result.Receipts = append(result.Receipts, *signOn.receipt)
	}
	var drifted []string
	if d.retiring {
		for _, prior := range r.Receipts {
			if prior.Kind == listenerReceipt {
				result.Receipts = append(result.Receipts, prior)
			}
		}
	} else {
		var receipts []engine.Receipt
		receipts, drifted = listenerReceipts(j, r, wants, narrowed, fsid)
		result.Receipts = append(result.Receipts, receipts...)
	}
	if len(pending) > 0 {
		return renewalObservation(result, r, d.cluster, pending), nil
	}
	switch {
	case adding && r.Outcome == "done":
		result.Verified, result.LiveDrift = false, true
		result.Note = "Add the dashboard sign-on of CephCluster/" + d.cluster
	case signOn.drift != "":
		result.Verified, result.LiveDrift = false, true
		result.Note = signOn.drift
	case signOn.receipt != nil && strings.HasPrefix(signOn.receipt.UID, "suspended/"):
		result.Note = "The dashboard sign-on of CephCluster/" + d.cluster + " is suspended; set spec.access.dashboard.oidc.suspended to false to resume it"
	}
	return pendingChanges(result, r, d.cluster, live, profiles, len(drifted) > 0), nil
}

// CEPH-52: a declared change of a built cluster that no path applies names
// its cause; a moved pin under an unchanged request stays unverified.
func movedPin(core bool, r engine.Record, s plan.Step) error {
	if core && r.Outcome == "done" && r.Request != s.Request {
		return diagnostics.ErrCephChangeUnsupported
	}
	return unverifiedCeph
}

func (d cephInstall) resourceAccess(j cephJob, live object) []engine.Access {
	switch spec := d.resource.Spec.(type) {
	case *api.CephObjectGatewaySpec:
		body, _ := j.units[len(j.units)-1].request["gateway"].(object)
		return j.layout.gatewayAccess(spec.ServiceRef, textField(body, "endpoint"), live)
	case *api.CephNFSExportSpec:
		return j.layout.nfsAccess(spec.ServiceRef)
	}
	return nil
}

func readyCeph(e object) bool {
	return e["exists"] == true && e["owned"] == true && e["ready"] == true && e["partial"] == false && e["removed"] == false && e["health"] != "HEALTH_ERR"
}

func (d cephInstall) roster(ctx context.Context, j cephJob, e object, previous []engine.Receipt) ([]engine.Receipt, error) {
	c := j.layout.core
	fsid := textField(c, "fsid")
	out := []engine.Receipt{{Kind: "CephCluster", Name: d.cluster, UID: textField(e, "incarnation"), Basis: fsid}, {Kind: "CephImage", Name: d.cluster, UID: textField(c, "image"), Basis: fsid}}
	out = append(out, engine.Receipt{Kind: "CephRelease", Name: j.release.DaemonImage, UID: j.release.HostPackageVersion, Basis: fsid})
	if rule := textField(c, "stretch.rule"); rule != "" {
		if pathValue(e, "stretch.enabled") != true {
			return nil, unverifiedCeph
		}
		out = append(out, engine.Receipt{Kind: "StretchRule", Name: rule, UID: rule, Basis: fsid})
	}
	var bootstrap string
	for _, host := range c["hosts"].([]object) {
		if host["name"] == c["bootstrap"] {
			bootstrap = textField(host, "machine")
		}
	}
	ssh, err := d.machine(bootstrap)
	if err != nil {
		return nil, err
	}

	type daemonEntry struct {
		Name    string   `json:"daemon_name"`
		Service string   `json:"service_name"`
		Host    string   `json:"hostname"`
		Status  string   `json:"status_desc"`
		Images  []string `json:"container_image_digests"`
	}
	var daemons []daemonEntry
	data, err := d.daemons(ctx, ssh, fsid)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, &daemons) != nil {
		return nil, unverifiedCeph
	}
	slices.SortFunc(daemons, func(a, b daemonEntry) int { return strings.Compare(a.Name, b.Name) })
	allowed := map[string]bool{}
	for _, host := range c["hosts"].([]object) {
		allowed[textField(host, "name")] = true
		devices, _ := host["devices"].([]object)
		for _, device := range devices {
			out = append(out, engine.Receipt{Kind: "CephDisk", Name: textField(host, "machine") + "/" + textField(device, "serial"), UID: fmt.Sprint(device["sizeBytes"]) + "/" + textField(device, "wwn"), Basis: fsid})
		}
	}
	var prior string
	core := 0
	for _, daemon := range daemons {
		if daemon.Name == "" || daemon.Name == prior || daemon.Status != "running" || !allowed[daemon.Host] {
			return nil, unverifiedCeph
		}
		prior = daemon.Name
		if hosts, ok := j.layout.delegated[daemon.Service]; ok && !slices.Contains(hosts, daemon.Host) {
			return nil, unverifiedCeph
		}
		kind := "CephAuxiliary"
		if slices.Contains(daemon.Images, textField(c, "image")) {
			kind = "CephDaemon"
			core++
		}
		receipt := engine.Receipt{Kind: kind, Name: daemon.Name, UID: daemon.Host, Basis: fsid}
		if len(previous) > 0 && !slices.Contains(previous, receipt) && !slices.Contains(j.layout.delegated[daemon.Service], daemon.Host) {
			return nil, unverifiedCeph
		}
		out = append(out, receipt)
	}
	if core == 0 {
		return nil, unverifiedCeph
	}
	return out, nil
}

func resourceEvidence(id string, live object, result engine.Observation, r engine.Record) (engine.Observation, error) {
	fsid := textField(live, "fsid")
	native := textField(live, "resource.id")
	if client, ok := strings.CutPrefix(id, "CephClient/"); ok {
		if textField(live, "client") != "client."+client {
			return engine.Observation{}, unverifiedCeph
		}
		native = "client." + client
	}
	path := textField(live, "resource.path")
	if fsid == "" || native == "" || id == "" {
		return engine.Observation{}, unverifiedCeph
	}
	result.Receipts = []engine.Receipt{{Kind: "CephResource", Name: id, UID: native, Basis: fsid}}
	if path != "" {
		result.Receipts = append(result.Receipts, engine.Receipt{Kind: "CephPath", Name: path, UID: native, Basis: fsid})
	}
	result.Identity = digest(result.Receipts)
	if len(r.Receipts) > 0 && !slices.Equal(r.Receipts, result.Receipts) {
		return engine.Observation{State: "foreign"}, nil
	}
	return result, nil
}
