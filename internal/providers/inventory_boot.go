package providers

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"time"

	"github.com/crmarques/bootwright/ansible"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/anaconda"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// LinuxBootRequired is the source of an inventory that waits for its boot.
const LinuxBootRequired = "Linux boot required"

type InventoryBoot struct {
	active     workspace.Context
	control    *Control
	host       *physical
	spec       *api.MachineHardware
	request    object
	path, cert string
	binding    inventoryBinding
	resume     bool
	next       string
}

func (j *InventoryBoot) Claim() workspace.MachineClaim { return j.host.proof }

func (p *runtime) discoveryMedia(name string, m *api.MachineSpec) (string, api.ServerReference, error) {
	image := m.Hardware.MaintenanceImageRef
	if m.OS.Install != nil {
		profile, ok := p.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
		if ok && profile.Installer != nil {
			return profile.Installer.ImageRef, profile.Installer.ArtifactServer, nil
		}
	}
	var server api.ServerReference
	for _, o := range p.b.Objects {
		c, ok := o.Spec.(*api.OpenShiftClusterSpec)
		if !ok {
			continue
		}
		media, ok := c.Install.MediaServer()
		if !ok {
			continue
		}
		for _, n := range c.Nodes {
			if n.MachineRef == name {
				if server.ServerRef != "" {
					return "", server, layoutError
				}
				server = media
			}
		}
	}
	if image == "" || server.ServerRef == "" {
		return "", server, errors.New("machines.discovery-unavailable: declare maintenanceImageRef and an Agent virtual media artifact server")
	}
	return image, server, nil
}

// planInventory prepares the boot of the plan's inventory step, whose
// dependencies prepare the image and the listener; the caller has already
// excluded a Machine that MACHINES-35 protects.
func (p *runtime) planInventory(name string, m *api.MachineSpec, control *Control, d *physical, state *engine.State) (Inventory, *InventoryBoot, error) {
	var none Inventory
	if state.Replacement != nil {
		return none, nil, errors.New("machines.discovery-unavailable: finish the pending replacement before a discovery boot")
	}
	prior, err := latestInventory(p.active, name)
	if err != nil {
		return none, nil, err
	}
	resume := prior.Binding.Operation != "" && prior.Evidence == nil
	if prior.Evidence != nil && prior.Binding.matches(d, p.active, p.op.Commit) {
		result, err := prior.Evidence.verify(prior.Binding, m.Hardware, d, time.Now())
		if err == nil {
			return result, nil, nil
		}
		// A fresh report that contradicts the declaration is refused; only an
		// expired report boots again.
		if !errors.Is(err, staleInventory) {
			mismatch, _ := ambiguous(err)
			return none, nil, mismatch
		}
	}
	if d.power != "Off" && !resume {
		next := "bootwright machine power stop --context " + p.active.Name + " --name " + name
		return none, nil, engine.Remedy{Next: next, Err: fmt.Errorf("%w: Machine/%s is powered on; power it off with %s, because a powered-off inventory is confirmed by a RAM-only Linux boot", diagnostics.ErrMachineOn, name, next)}
	}
	imageRef, server, err := p.discoveryMedia(name, m)
	if err != nil {
		return none, nil, err
	}
	image, ok := p.index["MachineImage/"+imageRef].Spec.(*api.MachineImageSpec)
	if !ok {
		return none, nil, layoutError
	}
	for _, need := range []string{api.MachineImage.ID(imageRef), api.ArtifactServer.ID(server.ServerRef)} {
		if _, planned := p.steps[need]; planned && state.Records[need].Outcome != "done" {
			return none, nil, engine.AwaitingInput
		}
	}
	artifact := image.Artifact
	if artifact == "" {
		artifact = workspace.ImageArtifact(image.SHA256)
	}
	media, path, err := p.store.InstallMedia(artifact, image.SHA256)
	if err != nil {
		return none, nil, &InventoryStop{next: "bootwright controller check --context " + p.active.Name,
			cause: "verify the catalog media for MachineImage/" + imageRef + " with bootwright controller check"}
	}
	base, dir, cert, err := p.mediaServer(server)
	if err != nil {
		return none, nil, errors.New("machines.discovery-unavailable: Linux inventory requires a local HTTPS artifact server")
	}
	if state.Records["ArtifactServer/"+server.ServerRef].Outcome != "done" {
		return none, nil, &InventoryStop{next: p.continueNext(state),
			cause: "the inventory listener of ArtifactServer/" + server.ServerRef + " has not run; the plan's ArtifactServer step prepares it before the inventory boot"}
	}
	ring, err := p.active.Keyring()
	if err != nil {
		return none, nil, err
	}
	leaf := ring.Current(cert)
	if len(leaf.Parts["tls.crt"]) == 0 || leaf.Expired(time.Now()) {
		return none, nil, &InventoryStop{next: p.continueNext(state),
			cause: "the certificate of ArtifactServer/" + server.ServerRef + " is missing or expired; renew it, then continue the operation"}
	}
	d.read = credentials(p.active, clonePins(p.op.SecretVersions, cert, leaf.ID))
	req, err := p.inventoryRequest(name, m, d, media, base, dir)
	if err != nil {
		return none, nil, err
	}
	binding := inventoryBinding{
		Owner: p.active.ID, Context: p.active.Name, Machine: name, Commit: p.op.Commit,
		Claim: d.proof.Identity(), UUID: d.proof.UUID,
		SystemSerial: d.proof.Serial, MACs: d.proof.Addresses, Tool: ansible.Digest(),
		Image: imageRef, Server: server, Media: media.Digest, Attempt: "attempt-000001",
	}
	binding.Request = digest([]any{req, binding, media.Pin, leaf.ID, control.step.Request})
	if resume {
		if !prior.Binding.matches(d, p.active, p.op.Commit) || prior.Binding.Request != binding.Request {
			return none, nil, errors.New("machines.discovery-unavailable: restore the interrupted inventory's original blueprint, hardware and media before resuming")
		}
		binding = prior.Binding
	} else {
		nonce := make([]byte, 48)
		rand.Read(nonce)
		binding.Operation = "op-" + hex.EncodeToString(nonce[:16])
		binding.Nonce = hex.EncodeToString(nonce[16:])
	}
	j := &InventoryBoot{active: p.active, control: control, host: d, spec: m.Hardware, request: req, path: path, cert: cert, binding: binding, resume: resume, next: p.continueNext(state)}
	return Inventory{Machine: name, Source: LinuxBootRequired, Claim: binding.Claim, Power: d.power, Note: d.inventoryProblem()}, j, nil
}

// continueNext names the command that continues the recorded operation: a
// different apply or discover would be refused while it is unfinished.
func (p *runtime) continueNext(state *engine.State) string {
	if p.op != nil && state.Last != nil && !state.Last.Complete && state.Last.ID == p.op.ID {
		return "bootwright operation resume --context " + p.active.Name + " --id " + p.op.ID
	}
	return "bootwright apply --context " + p.active.Name
}

func (p *runtime) inventoryRequest(name string, m *api.MachineSpec, d *physical, media workspace.Media, base, dir string) (object, error) {
	network, err := p.network(name)
	if err != nil {
		return nil, err
	}
	boot := anaconda.Installation{Address: network.Install}
	for _, a := range m.Network.Addresses {
		if a.Address == network.Install {
			boot.Interface = a.Interface
		}
	}
	boot.Prefix, err = p.prefix(m.SiteRef, network.Install)
	if err != nil || network.boot(&boot) != nil || anaconda.ValidateBootNetwork(anaconda.BootNetworkOf(boot)) != "" {
		return nil, errors.New("machines.discovery-unavailable: check the static install address, route, interfaces and VLAN")
	}
	suffix := "/private/os/discovery/" + name + "/" + p.active.ID
	return object{
		"version": inventoryVersion, "inventory": "boot", "deadlineSeconds": 1800, "placement": object{"connection": "local"},
		"identity":    object{"context": p.active.Name, "ownershipId": p.active.ID, "object": name},
		"bootMedia":   object{"name": media.Name, "size": media.Size, "sha256": media.Digest},
		"controller":  object{"endpoint": d.proof.Endpoint, "tlsVerify": true, "tlsVerification": d.verification(), "virtualMedia": d.mediaTrust()},
		"machinePort": object{"userVariable": "controllerUser", "passwordVariable": "controllerPassword", "caVariable": "controllerCA"},
		"network":     anaconda.BootNetworkOf(boot), "interfaces": network.Interfaces, "ssh": object{"port": 22},
		"private":         object{"url": base + suffix, "path": dir + suffix},
		"strictInventory": true,
	}, nil
}

func clonePins(pins map[string]string, ref, id string) map[string]string {
	copy := make(map[string]string, len(pins)+1)
	maps.Copy(copy, pins)
	copy[ref] = id
	return copy
}

// Recheck the reservation and the live hardware identity after confirmation.
func (j *InventoryBoot) check(ctx context.Context, after bool) error {
	d := j.host
	if _, err := d.Observe(ctx, j.control.step, j.control.record); err != nil {
		return err
	}
	if !j.binding.matches(d, j.active, j.binding.Commit) || d.power != "Off" && (after || !j.resume) {
		return invalidInventory
	}
	state, err := j.active.Records()
	if err != nil {
		return err
	}
	name := j.binding.Machine
	if installStarted(state, name) {
		return errors.New("machines.discovery-unavailable: the installation of Machine/" + name + " has started; an installed Machine never boots the inventory")
	}
	held, err := d.store.CheckClaim(d.proof)
	if err != nil {
		return err
	}
	// Only the claim of an Agent node whose cluster has not started may hold
	// the hardware during the boot (MACHINES-35).
	if held {
		if r := state.Records[api.Machine.ID(name)]; r.Action != "claim" || r.Outcome != "done" {
			return errors.New("machines.discovery-unavailable: the hardware claim of Machine/" + name + " is held without a recorded claim step; restore the context's records before any boot")
		}
		return nil
	}
	return d.store.RequireReservation(d.proof)
}

// InventoryStop is a RAM inventory that ended before its evidence: the
// collection's bounded cause first, and the command that resolves its phase.
type InventoryStop struct {
	cause, next string
	err         error
}

func (e *InventoryStop) Error() string {
	return "machines.discovery-unavailable: " + e.cause
}
func (e *InventoryStop) Unwrap() error { return e.err }
func (e *InventoryStop) Next() string  { return e.next }

// remedy carries the next command of an inventory stop to the step executor.
func remedy(err error) error {
	var stop *InventoryStop
	if errors.As(err, &stop) && stop.next != "" {
		return engine.Remedy{Err: err, Next: stop.next}
	}
	return err
}

// ActionCause keeps the play's own account for the step's retained cause.
func (e *InventoryStop) ActionCause() string {
	var play *runner.PlayError
	if errors.As(e.err, &play) {
		return play.ActionCause()
	}
	return e.cause
}

// Only the collection's own discovery diagnostic names a phase, right after
// its fixed description; native text later in a message never does.
var stoppedPhase = regexp.MustCompile(`^disk discovery stopped during [A-Za-z -]+ \(phase ([a-z-]+)\): `)

func (j *InventoryBoot) stopped(err error) error {
	name := j.binding.Machine
	stop := &InventoryStop{err: err, next: "bootwright logs --context " + j.active.Name + " --raw --step " + j.control.step.ID,
		cause: "RAM inventory did not finish. Check the artifact listener, virtual media and inventory SSH access, then repeat the command to resume it. " + err.Error()}
	var play *runner.PlayError
	if !errors.As(err, &play) || play.StopMessage() == "" {
		return stop
	}
	stop.cause = "RAM inventory stopped: " + play.StopMessage()
	phase := ""
	if m := stoppedPhase.FindStringSubmatch(play.StopMessage()); m != nil {
		phase = m[1]
	}
	switch phase {
	case "media-delivery", "publication":
		stop.next = j.next
		if stop.next == "" {
			stop.next = "bootwright apply --context " + j.active.Name
		}
	case "custody", "media", "ssh":
		stop.next = "bootwright controller check --context " + j.active.Name
	case "controller", "bmc-inventory", "media-insertion", "boot-selection", "power-on", "cleanup":
		stop.next = "bootwright machine bmc info --context " + j.active.Name + " --name " + name
	case "inventory":
		stop.next = "bootwright get --context " + j.active.Name + " --kind Machine --name " + name + " -o yaml"
	}
	return stop
}

func (j *InventoryBoot) Run(ctx context.Context) (Inventory, error) {
	var none Inventory
	if err := j.check(ctx, false); err != nil {
		return none, err
	}
	d := j.host
	auth, ca, err := d.bmcRead(d.login, d.bundle)
	if err != nil {
		return none, err
	}
	tls, _, err := d.read(j.cert, "")
	if err != nil {
		return none, err
	}
	parts := map[string][]byte{"controllerUser": auth["username"], "controllerPassword": auth["password"], "artifactCertificate": servingChain(tls)}
	if d.bundle != "" {
		parts["controllerCA"] = ca["ca.crt"]
	}
	paths, release, err := runner.Lend(parts)
	if err != nil {
		return none, err
	}
	defer release()
	wire, err := json.Marshal(j.binding)
	if err != nil {
		return none, err
	}
	paths["bindingBase64"] = base64.StdEncoding.EncodeToString(wire)
	paths["bootMediaPath"] = j.path
	record := inventoryRecord{Binding: j.binding}
	if !j.resume {
		if err = record.save(j.active); err != nil {
			return none, err
		}
	}
	const prefix = "bootwright_disk_discovery_"
	play, err := runner.BookFor("managedos/discovery_apply.yml")
	if err != nil {
		return none, err
	}
	raw, err := d.local.Local(ctx, play, object{prefix + "request": j.request, prefix + "material": paths, prefix + "digest": j.binding.Request})
	if err != nil {
		return none, j.stopped(err)
	}
	var result struct{ Evidence bootEvidence }
	if len(raw) > 128<<10 || json.Unmarshal(raw, &result) != nil || !result.Evidence.Completed || !result.Evidence.Cleaned || result.Evidence.Request != j.binding.Request || digest(result.Evidence.Report.Binding) != digest(j.binding) {
		return none, invalidInventory
	}
	if err = j.check(ctx, true); err != nil {
		return none, err
	}
	record.Evidence = &result.Evidence
	if err := record.save(j.active); err != nil {
		return none, err
	}
	return result.Evidence.verify(j.binding, j.spec, d, time.Now())
}
