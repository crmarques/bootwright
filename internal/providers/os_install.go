package providers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/anaconda"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/trust"
	"github.com/crmarques/bootwright/internal/workspace"
)

type osJob struct {
	osDocuments
	pin, hash string
	values    object
	parts     map[string][]byte
	root      inspectedDisk
	seen      *object
}

var systemUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (d osInstall) TrustSource() string {
	if d.profile.VSphereClone != nil {
		return "Enroll full clone of " + d.profile.VSphereClone.Template + " with private guestinfo and verify RHEL " + d.profile.OS.Version
	}
	source := "Install RHEL " + d.profile.OS.Version + " on the independently inspected blank root disk of " + d.name + " and enroll a unique SSH host key"
	if d.hardware != nil && d.m.Hardware.OverwritesRoot() {
		source = "Overwrite the verified root disk of " + d.name + " with RHEL " + d.profile.OS.Version + " and enroll a unique SSH host key"
	}
	if d.hardware != nil && d.hardware.mediaUnverified {
		source += ". Media exception: " + mediaExceptionWarning
	}
	return source
}

func (d osInstall) prepare(ctx context.Context, s plan.Step, r engine.Record) (osJob, error) {
	var j osJob
	h := d.hardware
	var seen engine.Observation
	var err error
	var port powerPort
	var uuid, serial string
	if d.vm() {
		seen, j.root, port, err = d.guestTarget(ctx, s, r)
		if err != nil {
			return j, err
		}
		if d.domain != nil {
			uuid = seen.Receipts[0].UID
		} else {
			uuid = seen.Receipts[2].UID
		}
	} else {
		seen, err = h.Observe(ctx, s, engine.Record{})
		if err != nil {
			return j, err
		}
		if !systemUUID.MatchString(h.proof.UUID) {
			return j, installUnverified
		}
		if r.Creator == "" {
			if h.power == "On" {
				return j, diagnostics.ErrMachineOn
			}
			if seen.State != "absent" || h.power != "Off" {
				return j, installUnverified
			}
			j.root, err = h.root(d.active.ID, d.name, seen.Pin, d.m.Hardware)
			if err != nil {
				return j, err
			}
		} else {
			if !seen.Verified || r.Request != s.Request {
				return j, installUnverified
			}
			parts, err := d.journal().Outputs(s.ID+"/installation", installAttempt(r))
			if err != nil || json.Unmarshal(parts["root"], &j.root) != nil {
				return j, installUnverified
			}
		}

		uuid, serial = h.proof.UUID, h.proof.Serial
	}
	j.osDocuments, err = d.documents(j.root)
	if err != nil {
		return j, err
	}
	if d.vm() {
		target := j.request["target"].(object)
		target["machinePort"], target["controller"] = port.port, port.controller
	}
	var file, imageName string
	if d.profile.Installer != nil {
		image, ok := d.index["MachineImage/"+d.profile.Installer.ImageRef].Spec.(*api.MachineImageSpec)
		if !ok {
			return j, installUnverified
		}
		id := "MachineImage/" + d.profile.Installer.ImageRef
		state, err := d.active.Records()
		if err != nil {
			return j, err
		}
		rec := state.Records[id]
		if rec.Outcome != "done" {
			return j, engine.AwaitingInput
		}
		if rec.Request != d.steps[id].Request || len(rec.Identity) != 64 || image.SHA256 != "" && image.SHA256 != rec.Identity {
			return j, installUnverified
		}
		artifact := image.Artifact
		if artifact == "" {
			artifact = workspace.ImageArtifact(rec.Identity)
		}
		a, aFile, err := d.store.InstallMedia(artifact, rec.Identity)
		if err != nil {
			return j, err
		}
		if rec.ApprovedPin != a.Pin {
			return j, installUnverified
		}
		j.request["bootMedia"] = object{"name": a.Name, "sha256": a.Digest, "size": a.Size}
		file, imageName = aFile, a.Name
	} else {
		imageName = d.profile.VSphereClone.Template
	}
	j.hash = digest(j.request)
	j.pin = digest([]string{seen.Pin, j.hash})
	if r.Creator != "" && j.pin != r.ApprovedPin {
		return j, installUnverified
	}
	marker, err := json.Marshal(map[string]string{"context": d.active.Name, "ownershipId": d.active.ID, "machine": d.name, "profile": d.m.OS.Install.ProfileRef, "image": imageName, "request": j.hash})
	if err != nil {
		return j, err
	}
	fleet, err := d.secret(j.keyRef)
	if err != nil {
		return j, err
	}
	pub, err := trust.ParseAuthorizedKey(string(fleet["ssh-publickey"]))
	if err != nil {
		return j, installUnverified
	}
	encode := func(value string) string { return base64.StdEncoding.EncodeToString([]byte(value)) }
	j.values = object{"creator": r.Creator, "authorizedKey": pub.Type + " " + pub.PublicKey, "fleetKeyType": pub.Type, "marker": string(marker), "bootMediaPath": file, "installerUUID": uuid, "uuid": encode(uuid), "serial": encode(serial), "guardedRoot": true, "installationProved": r.Outcome == "done"}
	if trust := d.bootMediaTrust(j.request); trust != nil {
		j.values["virtualMedia"] = trust
	}
	if d.vm() {
		j.parts = port.parts
		j.parts["fleetIdentity"] = fleet["ssh-privatekey"]
		maps.Copy(j.values, port.values)
	} else {
		secret, err := h.credentials(ctx, installPurpose, false)
		if err != nil {
			return j, err
		}
		j.parts = map[string][]byte{"controllerUser": secret.User, "controllerPassword": secret.Password, "fleetIdentity": fleet["ssh-privatekey"]}
		if h.bundle != "" {
			j.parts["controllerCA"] = secret.CA
		}
	}
	if j.certRef != "" {
		cert, err := d.secret(j.certRef)
		if err != nil {
			return j, err
		}
		j.parts["artifactCertificate"] = servingChain(cert)
	}
	if j.recoveryRef != "" {
		x, err := d.secret(j.recoveryRef)
		if err != nil {
			return j, err
		}
		if !anaconda.RecoveryCarried(x["token"]) {
			return j, installUnverified
		}
		j.parts["recoveryPassphrase"] = x["token"]
	}
	if v := j.subscription; v != nil {
		for name, ref := range map[string]string{"rhsmOrganization": v.OrganizationRef, "rhsmActivationKey": v.ActivationKeyRef} {
			x, err := d.secret(ref)
			if err != nil {
				return j, err
			}
			if !anaconda.InstallerCarried(x["token"]) {
				return j, installUnverified
			}
			j.parts[name] = x["token"]
		}
		if v.Satellite != nil {
			x, err := d.secret(v.Satellite.TrustBundleRef)
			if err != nil {
				return j, err
			}
			j.parts["rhsmSatelliteCA"] = x["ca.crt"]
		}
	}
	for _, part := range j.parts {
		if len(part) == 0 {
			return j, installUnverified
		}
	}
	return j, nil
}

// MACHINES-67: the media trust of the next boot, outside the request identity.
func (d osInstall) bootMediaTrust(request object) any {
	if !d.vm() {
		return d.hardware.mediaTrust()
	}
	target, _ := request["target"].(object)
	controller, _ := target["controller"].(object)
	return controller["virtualMedia"]
}

func (j osJob) invoke(ctx context.Context, run preparingRunner, keys map[string][]byte, record func([]byte) error) (trust.HostKey, string, error) {
	var none trust.HostKey
	key, err := trust.ParseAuthorizedKey(string(keys["ssh-publickey"]))
	if err != nil {
		return none, "", installUnverified
	}
	values := maps.Clone(j.values)
	values["hostKey"], values["hostKeyType"] = key.Type+" "+key.PublicKey, key.Type
	parts := maps.Clone(j.parts)
	if record != nil {
		parts["hostIdentity"], parts["hostIdentityPublic"] = keys["ssh-privatekey"], keys["ssh-publickey"]
	}
	paths, cleanup, err := runner.Lend(parts)
	if err != nil {
		return none, "", err
	}
	defer cleanup()
	const prefix = "bootwright_os_install_"
	vars := object{prefix + "request": j.request, prefix + "values": values, prefix + "material": paths, prefix + "digest": j.hash}
	var data []byte
	if record == nil {
		var book runner.Book
		if book, err = runner.BookFor("managedos/install_observe.yml"); err == nil {
			data, err = run.Local(ctx, book, vars)
		}
	} else {
		var book runner.Book
		if book, err = runner.BookFor("managedos/install_apply.yml"); err == nil {
			data, err = run.Prepared(ctx, book, vars, record)
		}
	}
	if err != nil {
		return none, "", err
	}
	var result struct{ Evidence object }
	if json.Unmarshal(data, &result) != nil || result.Evidence == nil {
		return none, "", installUnverified
	}
	e := result.Evidence
	if j.seen != nil {
		*j.seen = e
	}
	got, err := trust.ParseAuthorizedKey(textField(e, "hostKey"))
	if err != nil || got != key || e["request"] != j.hash || e["address"] != j.request["address"] || e["marker"] != values["marker"] || e["postcondition"] != true || e["power"] != "On" || e["media"] != "" || e["private"] != false || e["image"] != false {
		return none, "", installUnverified
	}
	consumer, err := registeredConsumer(j.request, e)
	if err != nil {
		return none, "", err
	}
	return key, consumer, nil
}

// OS-70: how an interrupted install continues, from what its observation
// read, or why it cannot. Only evidence for the frozen request and address
// chooses, and only a recorded power-on lets a machine found off be awaited;
// a recorded installer failure (OS-77) never does.
func installResume(e object, j osJob, proved bool) (string, string) {
	if e["request"] != j.hash || e["address"] != j.request["address"] {
		return "", "the observation answered for another installation request or address"
	}
	marker := textField(j.values, "marker")
	switch got := textField(e, "marker"); {
	case got == marker && got != "":
		return "installed", ""
	case got != "":
		return "", "the machine answers with the owner mark of another installation"
	}
	power := textField(e, "power")
	if proved {
		if power == "Off" {
			return "proved", ""
		}
		return "", "the installation proved its owner mark, but the machine is not powered off and does not answer"
	}
	resume, _ := e["resume"].(map[string]any)
	media, _ := resume["media"].(string)
	handoff, started, poweredOn, failed := resume["handoff"] == true, resume["started"] == true, resume["poweredOn"] == true, resume["failed"] == true
	switch {
	case resume == nil || resume["handoff"] == nil || resume["failed"] == nil:
		return "", "the observation did not read the hand-off and the installer start of the interrupted attempt"
	case power != "On" && power != "Off":
		return "", "the management controller did not report the power state"
	case media == "foreign":
		return "", "the machine holds media that this installation did not insert"
	case media != "own" && media != "none":
		return "", "the management controller did not report the inserted media"
	case !handoff && media != "none":
		return "", "the machine holds installer media although no hand-off was recorded"
	case failed && power == "Off":
		return "retry", ""
	case failed:
		return "", "the machine is powered on although its installer failed and Bootwright asked the controller to power the machine off; resume once it is powered off, and the installation starts again under a new acceptance"
	case !started && power == "Off":
		return "retry", ""
	case !started:
		return "", "the machine is powered on although this installation never started its installer"
	case !poweredOn && power == "Off":
		return "retry", ""
	case !poweredOn:
		return "", "the machine is powered on although its controller never acknowledged the installer's power-on; resume once it is powered off, and the installation starts again under a new acceptance"
	case media == "own" || power == "Off":
		return "await", ""
	}
	return "answer", ""
}

func validResume(mode string) bool {
	return slices.Contains([]string{"installed", "proved", "await", "answer", "retry"}, mode)
}

// The installer path only; a vSphere clone or a cloud-init seed is not resumed.
func (d osInstall) resumable(j osJob) bool {
	_, seeded := j.request["cloudInit"]
	return d.profile != nil && d.profile.Installer != nil && !seeded
}

func (d osInstall) frozen(ctx context.Context, s plan.Step, r engine.Record) (osJob, error) {
	if d.job != nil {
		return d.job(ctx, s, r)
	}
	return d.prepare(ctx, s, r)
}

func (d osInstall) operationID() string {
	if d.op != nil && d.op.ID != "" {
		return d.op.ID
	}
	return "<operation>"
}

// OS-70: a continuation, or a block that names what the observation found.
func (d osInstall) interrupted(s plan.Step, r engine.Record, j osJob, e object) (engine.Observation, error) {
	saved, err := d.journal().Outputs(s.ID+"/marker", installAttempt(r))
	if err != nil {
		return engine.Observation{}, err
	}
	marker := textField(j.values, "marker")
	mode, why := installResume(e, j, len(saved["marker"]) > 0 && string(saved["marker"]) == marker)
	if mode == "" {
		note := fmt.Sprintf("the installation of attempt %d by operation %s cannot continue by itself: %s. Fix that on the machine, then resume", r.Attempt, r.Operation, why)
		return engine.Observation{Note: note}, engine.Remedy{Err: installUnverified, Next: "bootwright operation resume --context <context> --id " + d.operationID()}
	}
	return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: j.pin, Continuation: mode, Note: "Continue the interrupted installation (" + mode + ")"}, nil
}

func (d osInstall) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var none engine.Observation
	if s.Action == "destroy" {
		return d.retireOS(ctx, s, r, false)
	}
	if err := d.installed(ctx, s, r); err != nil {
		return none, err
	}
	var keys map[string][]byte
	var err error
	if r.Creator != "" {
		if keys, err = d.journal().Outputs(s.ID+"/installation", installAttempt(r)); err != nil {
			return none, err
		}
	}
	// OS-70: an attempt that saved no host key published and booted nothing,
	// so a fresh proof of the machine retries it from the start.
	unstarted := r.Creator != "" && r.Outcome != "done" && len(keys) == 0
	frozen := r
	if unstarted {
		frozen = engine.Record{}
	}
	j, err := d.frozen(ctx, s, frozen)
	if err != nil {
		none.Note = inspectionNote(err)
		return none, err
	}
	if unstarted {
		if !d.resumable(j) || j.pin != r.ApprovedPin {
			return unfinishedInstall(d.name, r, installUnverified)
		}
		return engine.Observation{State: "partial", Stopped: true, RetrySafe: true, Pin: j.pin, Continuation: "retry", Note: "Continue the interrupted installation (retry)"}, nil
	}
	if r.Creator == "" {
		hosts, err := d.active.Hosts()
		if err != nil {
			return none, err
		}
		if _, ok := hosts.Find(d.name); ok {
			return engine.Observation{State: "foreign"}, nil
		}
		return engine.Observation{State: "absent", Stopped: true, Pin: j.pin}, nil
	}
	var seen object
	j.seen = &seen
	key, consumer, err := j.invoke(ctx, d.run, keys, nil)
	if err != nil {
		if o, refused, rerr := d.refusedAttempt(s, r, j, seen, err); refused || rerr != nil {
			return o, rerr
		}
		if o, failed, rerr := d.failedAttempt(s, r, j, seen, err); failed || rerr != nil {
			return o, rerr
		}
		if seen != nil && r.Outcome != "done" && errors.Is(err, installUnverified) && d.resumable(j) {
			return d.interrupted(s, r, j, seen)
		}
		return unfinishedInstall(d.name, r, err)
	}
	hosts, err := d.active.Hosts()
	if err != nil {
		return none, err
	}
	pin, ok := hosts.Find(d.name)
	if !ok || pin.HostKey() != key || pin.Address != j.request["address"] || pin.Port != 22 {
		return none, diagnostics.ErrHostKeyNotTrusted
	}
	if d.vm() {
		id := j.pin
		receipts := append([]engine.Receipt{{Kind: "HostKey", Name: d.name, UID: key.Fingerprint(), Basis: id}}, consumerReceipt(j.request, consumer, id)...)
		return engine.Observation{State: "present", Verified: true, Pin: id, Identity: id, Receipts: receipts}, nil
	}
	id := d.hardware.proof.Identity()
	receipts := append([]engine.Receipt{{Kind: "BareMetalHost", Name: d.name, UID: d.hardware.proof.UUID, Basis: id}, {Kind: "RootDisk", Name: j.root.receiptName(), UID: j.root.WWN, Basis: id}, {Kind: "HostKey", Name: d.name, UID: key.Fingerprint(), Basis: id}}, consumerReceipt(j.request, consumer, id)...)
	return engine.Observation{State: "present", Verified: true, Pin: j.pin, Identity: id, Receipts: receipts}, nil
}

// SAFETY-62: an interrupted installation whose end the host does not prove
// stays blocked, and the block says why and what to review.
func unfinishedInstall(name string, r engine.Record, err error) (engine.Observation, error) {
	if r.Outcome == "done" || !errors.Is(err, installUnverified) {
		return engine.Observation{}, err
	}
	note := fmt.Sprintf("the installation of attempt %d by operation %s does not show its verified end: the installed system powered on from its root disk, the installer media ejected and the published image and private material removed. Bootwright cannot read from here how far it got, so the Machine stays blocked until the host shows that end or an observation chooses how it continues (OS-70); otherwise review its removal and a new installation", r.Attempt, r.Operation)
	return engine.Observation{Note: note}, engine.Remedy{Err: err, Next: "bootwright destroy --context <context> --kind Machine --name " + name + " --dry-run"}
}

// OS-70, OS-71: a later attempt continues the first one, under its host key,
// root disk and approval, and only after the machine reads the same again.
func (d osInstall) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	if r.Attempt < 1 || attempt(r) == "" || r.Identity != "" {
		return installUnverified
	}
	mode := ""
	if r.Attempt != 1 {
		if mode = r.Continuation; !validResume(mode) {
			return installUnverified
		}
	}
	anchor := installAttempt(r)
	keys, err := d.journal().Outputs(s.ID+"/installation", anchor)
	if err != nil {
		return err
	}
	fresh := len(keys) == 0
	if fresh != (mode == "") && mode != "retry" {
		return installUnverified
	}
	frozen := r
	if fresh {
		frozen = engine.Record{}
	}
	j, err := d.frozen(ctx, s, frozen)
	if err != nil {
		return err
	}
	if j.pin != r.ApprovedPin || mode != "" && !d.resumable(j) {
		return installUnverified
	}
	if mode != "" && !fresh {
		var seen object
		j.seen = &seen
		key, _, err := j.invoke(ctx, d.run, keys, nil)
		if err == nil {
			return d.active.PinInstalledHost(d.name, textField(j.request, "address"), key)
		}
		if seen == nil {
			return err
		}
		saved, err := d.journal().Outputs(s.ID+"/marker", anchor)
		if err != nil {
			return err
		}
		marker := textField(j.values, "marker")
		if got, _ := installResume(seen, j, len(saved["marker"]) > 0 && string(saved["marker"]) == marker); got != mode {
			return installUnverified
		}
	}
	// OS-71: a physical retry writes the disk again only after this run
	// reviewed its root, and proves that root before any clear review is spent.
	if !d.vm() && mode == "retry" {
		if d.hardware.reviewedRoot == "" {
			return diskUnproved
		}
		if !fresh {
			root, err := d.hardware.root(d.active.ID, d.name, d.hardware.proof.Identity(), d.m.Hardware)
			if err != nil {
				return err
			}
			if was, now := digest(j.root), digest(root); was != now {
				return diskUnproved
			}
		}
	}
	if mode == "" || mode == "retry" {
		if err = d.consumeClearReview(s.ID); err != nil {
			return err
		}
	}
	if !d.vm() && fresh {
		if err = d.hardware.Act(ctx, s, r); err != nil {
			return err
		}
	}
	if fresh {
		if keys, err = workspace.NewHostKey(); err != nil {
			return err
		}
		if keys["root"], err = json.Marshal(j.root); err != nil {
			return err
		}
		if err = d.journal().SaveOutputs(s.ID+"/installation", anchor, keys); err != nil {
			return err
		}
	}
	j.values["creator"] = r.Creator
	if mode != "" {
		j.values["resume"] = mode
	}
	if mode == "proved" {
		j.values["installationProved"] = true
	}
	key, _, err := j.invoke(ctx, d.run, keys, func(b []byte) error {
		var proof struct{ Marker string }
		if json.Unmarshal(b, &proof) != nil || strings.TrimSpace(proof.Marker) == "" || proof.Marker != j.values["marker"] {
			return installUnverified
		}
		return d.journal().SaveOutputs(s.ID+"/marker", anchor, map[string][]byte{"marker": []byte(proof.Marker)})
	})
	if err != nil {
		return d.recordRefusal(s, r, err)
	}
	return d.active.PinInstalledHost(d.name, textField(j.request, "address"), key)
}
