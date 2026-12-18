package providers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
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
			parts, err := d.active.Outputs(s.ID+"/installation", attempt(r))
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
	if json.Unmarshal(data, &result) != nil {
		return none, "", installUnverified
	}
	e := result.Evidence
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

func (d osInstall) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var none engine.Observation
	if s.Action == "destroy" {
		return d.retireOS(ctx, s, r, false)
	}
	if err := d.installed(ctx, s, r); err != nil {
		return none, err
	}
	j, err := d.prepare(ctx, s, r)
	if err != nil {
		none.Note = inspectionNote(err)
		return none, err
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
	keys, err := d.active.Outputs(s.ID+"/installation", attempt(r))
	if err != nil {
		return none, err
	}
	key, consumer, err := j.invoke(ctx, d.run, keys, nil)
	if err != nil {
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
	note := fmt.Sprintf("the installation of attempt %d by operation %s does not show its verified end: the installed system powered on from its root disk, the installer media ejected and the published image and private material removed. This build cannot continue an interrupted OS installation, so the Machine stays blocked until the host shows that end; otherwise review its removal and a new installation", r.Attempt, r.Operation)
	return engine.Observation{Note: note}, engine.Remedy{Err: err, Next: "bootwright destroy --context <context> --kind Machine --name " + name + " --dry-run"}
}

func (d osInstall) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	if r.Attempt != 1 || attempt(r) == "" || r.Identity != "" {
		return installUnverified
	}
	j, err := d.prepare(ctx, s, engine.Record{})
	if err != nil {
		return err
	}
	if j.pin != r.ApprovedPin {
		return installUnverified
	}
	if err = d.consumeClearReview(s.ID); err != nil {
		return err
	}
	if !d.vm() {
		if err = d.hardware.Act(ctx, s, r); err != nil {
			return err
		}
	}
	keys, err := workspace.NewHostKey()
	if err != nil {
		return err
	}
	keys["root"], err = json.Marshal(j.root)
	if err != nil {
		return err
	}
	if err = d.active.SaveOutputs(s.ID+"/installation", attempt(r), keys); err != nil {
		return err
	}
	j.values["creator"] = r.Creator
	key, _, err := j.invoke(ctx, d.run, keys, func(b []byte) error {
		var proof struct{ Marker string }
		if json.Unmarshal(b, &proof) != nil || strings.TrimSpace(proof.Marker) == "" || proof.Marker != j.values["marker"] {
			return installUnverified
		}
		return d.active.SaveOutputs(s.ID+"/marker", attempt(r), map[string][]byte{"marker": []byte(proof.Marker)})
	})
	if err != nil {
		return err
	}
	return d.active.PinInstalledHost(d.name, textField(j.request, "address"), key)
}
