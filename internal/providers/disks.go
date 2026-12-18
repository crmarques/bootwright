package providers

import (
	"fmt"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/anaconda"
	"github.com/crmarques/bootwright/internal/diskid"
	"github.com/crmarques/bootwright/internal/engine"
)

// Request drive reads only for an installation that can use them. Ordinary
// power commands and observation of an installed host need no disk access.
func (d *physical) requestRootInventory(hw *api.MachineHardware) {
	if hw.OverwritesRoot() {
		d.readDisks = true
	}
}

func (d *physical) overwriteRoot(owner, name, claim string, hw *api.MachineHardware) (inspectedDisk, error) {
	root := hw.RootDisk
	if root.Discover != nil || root.SizeBytes == nil || root.WWN == "" && root.SerialNumber == "" ||
		d.proof.Context != owner || d.proof.Machine != "Machine/"+name || d.proof.UUID == "" || d.proof.Identity() != claim {
		return inspectedDisk{}, diskUnproved
	}
	if d.power != "Off" {
		return inspectedDisk{}, inspectionProblem("Machine/" + name + " must be powered off before root overwrite")
	}
	if d.linuxPending {
		return inspectedDisk{}, d.pendingRoot(name)
	}
	disk, err := d.selectDrive(hw)
	// After an approval of the declared identity, a report that does not
	// select exactly those disks is a known mismatch (MACHINES-33).
	if err != nil && d.reviewedDeclared {
		return inspectedDisk{}, ambiguousDisk("Machine/" + name + " — the Linux inventory does not match the declared OS disk, capacity and data disks that the plan approved")
	}
	if inspectionNote(err) != "" {
		return inspectedDisk{}, err
	}
	if err != nil || !diskid.ValidSize(disk.Size) || !diskid.ValidSerial(disk.Serial) && !disk.validVolume() || disk.WWN != "" && !diskid.ValidWWN(disk.WWN) {
		return inspectedDisk{}, inspectionProblem("Machine/" + name + " — Redfish or the Linux inventory must uniquely match the declared OS disk, capacity and all data disks before overwrite")
	}
	if !d.acceptsRoot(claim, disk) {
		if d.reviewedDeclared {
			return inspectedDisk{}, ambiguousDisk("Machine/" + name + " — the Linux inventory does not match the declared OS disk that the plan approved")
		}
		return inspectedDisk{}, inspectionProblem("Machine/" + name + " — the reviewed OS disk changed")
	}
	return disk, nil
}

// Recheck the inspection even when the consent preview had to defer the
// installer until a preceding claim or credential was ready.
func (d *physical) root(owner, name, claim string, hw *api.MachineHardware) (inspectedDisk, error) {
	if hw.OverwritesRoot() {
		return d.overwriteRoot(owner, name, claim, hw)
	}
	proof, err := inspectionFor(owner, name)
	var disk inspectedDisk
	if err == nil {
		disk, err = d.validateInspection(proof, time.Now(), claim, hw)
	}
	if err != nil {
		return inspectedDisk{}, inspectionProblem(inspectionPath(owner, name) + " — " + inspectionNote(err))
	}
	return disk, nil
}

// Admission is time-limited. During the same run, require the exact
// admitted bytes at every subsequent read, even on a long installation.
func (d *physical) validateInspection(proof rootInspection, now time.Time, claim string, hw *api.MachineHardware) (inspectedDisk, error) {
	if d.inspectionHash != "" {
		if d.inspectionHash != proof.hash {
			return inspectedDisk{}, inspectionProblem("the inspection changed after review")
		}
		now = proof.Checked
	}
	disk, err := proof.selectRoot(now, claim, hw)
	if err != nil {
		return inspectedDisk{}, err
	}
	if !d.acceptsRoot(claim, disk) {
		return inspectedDisk{}, inspectionProblem("the reviewed root disk changed")
	}
	d.inspectionHash = proof.hash
	return disk, nil
}

// A review of the declared identity accepts any root that matched it
// exactly, which selectDrive already requires of an overwrite root.
func (d *physical) acceptsRoot(claim string, disk inspectedDisk) bool {
	if d.reviewedDeclared {
		return d.hardware.OverwritesRoot() && d.reviewedRoot == digest([]any{claim, declaredRoot(d.hardware)})
	}
	return d.reviewedRoot == "" || d.reviewedRoot == digest([]any{claim, disk})
}

// approveDeclared reviews the declared identity of a root that the plan's
// inventory step proves later (MACHINES-33, MACHINES-65).
func (d *physical) approveDeclared(hw *api.MachineHardware, consumer string) object {
	declared := declaredRoot(hw)
	d.reviewedRoot, d.reviewedDeclared = digest([]any{d.proof.Identity(), declared}), true
	return object{"class": "data-loss", "object": d.proof.Machine, "consumer": consumer, "identity": d.reviewedRoot, "machineUUID": d.proof.UUID,
		"macAddresses": slices.Clone(d.proof.Addresses), "serialNumber": declared["serialNumber"], "wwn": declared["wwn"], "sizeBytes": declared["sizeBytes"],
		"action": "overwrite-root", "inventory": "planned"}
}
func (d *physical) approveRoot(disk inspectedDisk, consumer string) object {
	d.reviewedRoot = digest([]any{d.proof.Identity(), disk})
	effect := object{"class": "data-loss", "object": d.proof.Machine, "consumer": consumer, "identity": d.reviewedRoot, "machineUUID": d.proof.UUID, "macAddresses": slices.Clone(d.proof.Addresses), "serialNumber": disk.Serial, "wwn": disk.WWN, "sizeBytes": disk.Size, "action": "install"}
	if disk.validVolume() {
		if disk.Serial == "" {
			delete(effect, "serialNumber")
		}
		effect["volumeProof"] = disk.VolumeProof
	}
	return effect
}

func missingMachineProof(id string) error {
	return inspectionProblem(id + " has no verified hardware inventory. Resolve the blocked step of " + id + " first, then repeat bootwright apply --dry-run before reviewing disk changes")
}

// A rootHost installs onto a root disk that only its own inspection proves.
// Bare metal is the only one; a virtual guest's disk is proved by the
// allocation request that creates it (guestInstallReview).
type rootHost interface {
	engine.Driver
	machineUUID() string
	requestRootInventory(hw *api.MachineHardware)
	root(owner, name, claim string, hw *api.MachineHardware) (inspectedDisk, error)
	installReview(name, consumer string, hw *api.MachineHardware) (object, error)
	agentDisks(name string, hw *api.MachineHardware) error
}

func (d *physical) machineUUID() string { return d.proof.UUID }

// The Agent installer formats other bootable disks; the RHEL installer touches only declared disks.
func (d *physical) agentDisks(name string, hw *api.MachineHardware) error {
	if hw.OverwritesRoot() && d.linuxUndeclared > 0 {
		return ambiguousDisk(fmt.Sprintf("Machine/%s — Linux shows a local disk that is not declared; declare it as a data disk or remove it before an OpenShift install", name))
	}
	return nil
}

// A createdRoot guest receives a root disk that its provider creates from the
// reviewed allocation request. Only such a guest takes guestInstallReview; any
// other machine without a rootHost review is refused.
type createdRoot interface {
	machinePort
	createdRoot()
}

func (*sphereVM) createdRoot()    {}
func (*virtMachine) createdRoot() {}
func (*domain) createdRoot()      {}

func (d *physical) installReview(name, consumer string, hw *api.MachineHardware) (object, error) {
	if d.claim.Machine != "Machine/"+name {
		return nil, diskUnproved
	}
	if d.proof.UUID == "" {
		return nil, missingMachineProof(d.claim.Machine)
	}
	if root := hw.RootDisk; d.linuxPending && hw.OverwritesRoot() && root.Discover == nil && root.SizeBytes != nil && (root.WWN != "" || root.SerialNumber != "") {
		return d.approveDeclared(hw, consumer), nil
	}
	if d.reviewedDeclared {
		d.reviewedRoot, d.reviewedDeclared = "", false
	}
	disk, err := d.root(d.proof.Context, name, d.proof.Identity(), hw)
	if err != nil {
		return nil, err
	}
	effect := d.approveRoot(disk, consumer)
	if hw.OverwritesRoot() {
		effect["action"] = "overwrite-root"
	}
	return effect, nil
}

func (d workerJoin) diskEffects(review diskReview, decision engine.Decision) ([]object, error) {
	if review.records[decision.Step].Creator != "" {
		return nil, nil
	}
	effect, err := d.host.installReview(d.node.spec.MachineRef, decision.Step, d.node.machine.Hardware)
	if err != nil {
		return nil, err
	}
	if err = d.host.agentDisks(d.node.spec.MachineRef, d.node.machine.Hardware); err != nil {
		return nil, err
	}
	if effect["action"] != "overwrite-root" {
		effect["action"] = "join"
	}
	return []object{effect}, nil
}

// Render and review exactly the same install-only targets. Removal policy
// and the later Ceph initialization request grant no install permission.
func (d osInstall) clearTargets() ([]anaconda.ClearTarget, error) {
	var targets []anaconda.ClearTarget
	for _, disk := range d.m.Hardware.DataDisks {
		if disk.OnInstall != "metadataClear" {
			continue
		}
		if d.guest != nil || d.hardware == nil || !diskid.ValidSerial(disk.SerialNumber) || !diskid.ValidSize(disk.SizeBytes) {
			return nil, diskUnproved
		}
		t := anaconda.ClearTarget{SerialNumber: disk.SerialNumber, SizeBytes: disk.SizeBytes, WWN: disk.WWN, Intervals: diskid.MetadataClearRegions(disk.SizeBytes)}
		if disk.WWN != "" {
			if !diskid.ValidWWN(disk.WWN) {
				return nil, diskUnproved
			}
			t.DeviceName = "/dev/disk/by-id/wwn-" + disk.WWN
		}
		targets = append(targets, t)
	}
	slices.SortFunc(targets, anaconda.CompareClearTargets)
	return targets, nil
}

func (d *physical) clearReviewID(consumer string, targets []anaconda.ClearTarget) string {
	return digest([]any{d.proof.Identity(), d.reviewedRoot, consumer, targets})
}

func (d *physical) reviewClears(consumer string, targets []anaconda.ClearTarget) []object {
	var effects []object
	d.reviewedClear = d.clearReviewID(consumer, targets)
	for _, t := range targets {
		effects = append(effects, object{"class": "data-loss", "object": d.proof.Machine, "consumer": consumer,
			"action": "clear-on-install", "method": "metadataClear", "identity": digest([]any{d.reviewedClear, t}),
			"machineUUID": d.proof.UUID, "macAddresses": slices.Clone(d.proof.Addresses),
			"serialNumber": t.SerialNumber, "wwn": t.WWN, "sizeBytes": t.SizeBytes})
	}
	return effects
}

func (d osInstall) consumeClearReview(consumer string) error {
	targets, err := d.clearTargets()
	if err != nil {
		return err
	}
	if d.hardware == nil {
		return nil
	}
	reviewed := d.hardware.reviewedClear
	d.hardware.reviewedClear = ""
	if len(targets) == 0 && reviewed == "" {
		return nil
	}
	if d.hardware.reviewedRoot == "" || reviewed != d.hardware.clearReviewID(consumer, targets) {
		return diskUnproved
	}
	return nil
}

func (d osInstall) diskEffects(review diskReview, decision engine.Decision) ([]object, error) {
	// OS-71: only a retry writes the disk again; every other continuation
	// finishes the install its first attempt's acceptance covers.
	if validResume(decision.Continuation) && decision.Continuation != "retry" {
		return nil, nil
	}
	targets, err := d.clearTargets()
	if err != nil {
		return nil, err
	}
	if d.vm() {
		alloc := d.steps[decision.Step+"/allocate"]
		rec := review.records[alloc.ID]
		if alloc.Request == "" || rec.Outcome != "" && (rec.Outcome != "done" || rec.Identity == "" || rec.Request != alloc.Request) {
			return nil, diskUnproved
		}
		return []object{{"class": "data-loss", "object": decision.Step, "action": "enroll", "allocation": alloc.Request, "identity": rec.Identity, "receipts": rec.Receipts, "pending": rec.Outcome == ""}}, nil
	}
	prior := review.records[decision.Step]
	if decision.Continuation != "retry" && (len(targets) > 0 || d.m.Hardware.OverwritesRoot()) && (prior.Attempt != 0 || prior.Creator != "" || prior.Identity != "") {
		return nil, diskUnproved
	}
	effect, err := d.hardware.installReview(d.name, decision.Step, d.m.Hardware)
	if err != nil {
		return nil, err
	}
	effects := []object{effect}
	if len(targets) > 0 {
		effects = append(effects, d.hardware.reviewClears(decision.Step, targets)...)
	}
	return effects, nil
}

func (d clusterInstall) diskEffects(review diskReview, decision engine.Decision) ([]object, error) {
	var effects []object
	if decision.Continuation == "wait" || decision.Continuation == "cleanup" {
		return nil, nil
	}
	if r := review.records[decision.Step]; r.Attempt > 0 && len(d.op.Rebuilds[d.name].Steps) > 0 {
		clean, err := readCleanProof(d.active, decision.Step, installAttempt(r))
		if err != nil {
			return nil, err
		}
		if clean.stored && clean.pin == r.ApprovedPin {
			return nil, nil
		}
	}
	var problems []string
	for _, n := range d.spec.Nodes {
		id := "Machine/" + n.MachineRef
		m := d.index[id].Spec.(*api.MachineSpec)
		target := review.drivers[id]
		if host, ok := target.(rootHost); ok {
			effect, err := host.installReview(n.MachineRef, decision.Step, m.Hardware)
			if note := inspectionNote(err); note != "" {
				problems = append(problems, note)
				continue
			}
			if err != nil {
				return nil, err
			}
			if err = host.agentDisks(n.MachineRef, m.Hardware); err != nil {
				return nil, err
			}
			effects = append(effects, effect)
			continue
		}
		if _, ok := target.(createdRoot); !ok {
			return nil, diskUnproved
		}
		effect, err := d.guestInstallReview(review, id, decision.Step, m.Hardware)
		if err != nil {
			return nil, err
		}
		effects = append(effects, effect)
	}

	if len(problems) > 0 {
		return nil, inspectionProblem(strings.Join(problems, ". "))
	}
	return effects, nil
}

// The review of a guest names the allocation and provider requests that
// create its disk, and the recorded identity once that allocation is done.
func (d clusterInstall) guestInstallReview(review diskReview, id, consumer string, hw *api.MachineHardware) (object, error) {
	s := d.steps[id]
	parent := d.steps["MachineProvider/"+hw.ProviderRef]
	if s.Request == "" || parent.Request == "" {
		return nil, diskUnproved
	}
	rec := review.records[id]
	effect := object{"class": "data-loss", "action": "install", "object": id, "consumer": consumer, "request": s.Request, "provider": parent.ID, "providerRequest": parent.Request}
	if rec.Outcome == "done" {
		if rec.Identity == "" || len(rec.Receipts) == 0 {
			return nil, diskUnproved
		}
		effect["identity"], effect["receipts"] = rec.Identity, rec.Receipts
		return effect, nil
	}
	if rec.Outcome != "" {
		return nil, diskUnproved
	}
	effect["identity"], effect["pending"] = digest([]string{d.active.ID, s.ID, s.Request, parent.Request}), true
	return effect, nil
}

// CEPH-69: an OSD disk of a guest is named by its Machine, its allocation
// and the serial that the domain gives it.
func (d cephInstall) guestDiskEffects(review diskReview, name, id, consumer string, hw *api.MachineHardware) ([]object, error) {
	devices, err := d.guestDisks(name, hw)
	if err != nil {
		return nil, err
	}
	alloc := d.steps[id+"/allocate"]
	rec := review.records[alloc.ID]
	if len(devices) > 0 && (alloc.Request == "" || rec.Outcome != "" && (rec.Outcome != "done" || rec.Identity == "" || rec.Request != alloc.Request)) {
		return nil, diskUnproved
	}
	var effects []object
	for _, disk := range devices {
		effects = append(effects, object{"class": "data-loss", "action": "initialize-osd", "object": id, "consumer": consumer, "identity": digest([]any{alloc.Request, rec.Identity, disk}), "allocation": alloc.Request, "pending": rec.Outcome == "", "serialNumber": disk["serial"], "sizeBytes": disk["sizeBytes"]})
	}
	return effects, nil
}

func (d cephInstall) diskEffects(review diskReview, decision engine.Decision) ([]object, error) {
	var effects []object
	if d.resource != nil {
		return nil, nil
	}
	spec := d.index[decision.Step].Spec.(*api.CephClusterSpec)
	for _, host := range spec.Topology.Hosts {
		id := "Machine/" + host.MachineRef
		m := d.index[id].Spec.(*api.MachineSpec)
		if m.Hardware != nil && m.Hardware.ProviderRef != "" && m.OS.Install != nil {
			guest, err := d.guestDiskEffects(review, host.MachineRef, id, decision.Step, m.Hardware)
			if err != nil {
				return nil, err
			}
			effects = append(effects, guest...)
			continue
		}
		if m.Hardware == nil || len(m.Hardware.DataDisks) == 0 {
			continue
		}
		target, ok := review.drivers[id].(osInstall)
		if !ok || target.hardware == nil {
			return nil, diskUnproved
		}
		if target.hardware.proof.UUID == "" {
			return nil, missingMachineProof(id)
		}
		claim := target.hardware.proof
		for _, disk := range m.Hardware.DataDisks {
			effects = append(effects, object{"class": "data-loss", "action": "initialize-osd", "object": id, "consumer": decision.Step, "identity": digest([]any{claim.Identity(), disk}), "machineUUID": claim.UUID, "macAddresses": slices.Clone(claim.Addresses), "serialNumber": disk.SerialNumber, "wwn": disk.WWN, "sizeBytes": disk.SizeBytes})
		}
	}
	return effects, nil
}
