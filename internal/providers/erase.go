package providers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diskid"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

var incompleteErase = errors.New("machines.erase-incomplete")

func eraseTargets(hw *api.MachineHardware, root inspectedDisk) ([]object, error) {
	if hw == nil || hw.RootDisk == nil || root.Serial == "" && !root.validVolume() || root.WWN == "" {
		return nil, diskUnproved
	}
	var targets []object
	add := func(method, serial, wwn string, size int64) error {
		if method == "" || method == "retain" {
			return nil
		}
		if method != "metadataClear" && method != "logicalOverwrite" || !diskid.ValidSerial(serial) || size <= 0 || size%4096 != 0 {
			return diskUnproved
		}
		t := object{"method": method, "serialNumber": serial, "sizeBytes": size}
		if wwn != "" {
			if !diskid.ValidWWN(wwn) {
				return diskUnproved
			}
			t["wwn"] = wwn
			t["deviceName"] = "/dev/disk/by-id/wwn-" + wwn
		}
		targets = append(targets, t)
		return nil
	}
	if err := add(hw.RootDisk.OnRemoval, root.Serial, root.WWN, root.Size); err != nil {
		return nil, err
	}
	for _, disk := range hw.DataDisks {
		if disk.SerialNumber == root.Serial || disk.WWN == root.WWN {
			return nil, diskUnproved
		}
		if err := add(disk.OnRemoval, disk.SerialNumber, disk.WWN, disk.SizeBytes); err != nil {
			return nil, err
		}
	}
	return targets, nil
}

func verifyErasure(raw []byte, hash, lineage, uuid string, macs []string, targets []object) (bool, error) {
	var response struct {
		Evidence struct {
			Version, Request  string
			Prepared, Removed *bool
			Receipt           json.RawMessage
		}
	}
	if len(raw) > 1<<20 || json.Unmarshal(raw, &response) != nil {
		return false, incompleteErase
	}
	e := response.Evidence
	if e.Version != "physical-erase-v1" || e.Request != hash || e.Prepared == nil || e.Removed == nil {
		return false, incompleteErase
	}
	if !*e.Removed {
		return false, nil
	}
	completed := make([]object, len(targets))
	for i, t := range targets {
		size := t["sizeBytes"].(int64)
		count := size
		if t["method"] == "metadataClear" {
			count = 0
			for _, region := range diskid.MetadataClearRegions(size) {
				count += region.Length
			}
		}
		completed[i] = maps.Clone(t)
		completed[i]["written"], completed[i]["verified"] = count, count
	}
	var got object
	expected := object{"version": e.Version, "request": hash, "state": "complete", "originalAttempt": lineage, "uuid": uuid, "macs": macs, "targets": completed}
	if !*e.Prepared || len(targets) == 0 || json.Unmarshal(e.Receipt, &got) != nil || digest(got) != digest(expected) {
		return false, incompleteErase
	}
	return true, nil
}

func eraseOwner(r engine.Record) string {
	return digest([]any{r.Identity, r.Request, r.Creator, r.Receipts, r.RetirementID})
}
func (d osInstall) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if s.Action != "destroy" || r.Outcome != "retiring" || r.RetirementID == "" {
		return retirementBlocked
	}
	o, err := d.retireOS(ctx, s, r, true)
	if err != nil {
		return err
	}
	if o.State != "absent" || !o.Stopped {
		return incompleteErase
	}
	return nil
}

func (d osInstall) retireOS(ctx context.Context, s plan.Step, r engine.Record, write bool) (engine.Observation, error) {
	var none engine.Observation
	if r.Identity == "" || r.Request != s.Request || attempt(r) == "" {
		return none, retirementBlocked
	}
	if d.vm() {
		return d.retireGuest(ctx, s, r, write)
	}
	if d.hardware == nil {
		return none, retirementBlocked
	}
	s.Action = r.Action
	h := d.hardware
	proof, err := h.inspect(ctx, s)
	if err != nil || proof.Identity() != r.Identity {
		return none, diskUnproved
	}
	held, err := h.store.CheckClaim(proof)
	if err != nil {
		return none, err
	}
	if !held && r.Outcome == "retiring" && r.RetirementID != "" && h.power == "Off" {
		// Cleanup may have released the claim before the final record write.
		if !h.erase && releasedAccess(d.journal(), s, r) {
			return engine.Observation{State: "absent", Stopped: true}, nil
		}
		saved, e := d.journal().Outputs(s.ID+"/erase", r.RetirementID)
		if e == nil && string(saved["owner"]) == eraseOwner(r) && len(saved["receipt"]) > 0 {
			return engine.Observation{State: "absent", Stopped: true}, nil
		}
	}
	if !held {
		return none, diskUnproved
	}
	j, err := d.prepare(ctx, s, r)
	if err != nil {
		return none, err
	}
	if !slices.Contains(r.Receipts, engine.Receipt{Kind: "RootDisk", Name: j.root.receiptName(), UID: j.root.WWN, Basis: r.Identity}) {
		return none, diskUnproved
	}
	return d.removeInstalled(ctx, s, r, j, proof, write)
}

// OS-50: the recorded consumer is unregistered before the disks are erased
// or released.
func (d osInstall) removeInstalled(ctx context.Context, s plan.Step, r engine.Record, j osJob, proof workspace.MachineClaim, write bool) (engine.Observation, error) {
	var none engine.Observation
	h := d.hardware
	targets, err := eraseTargets(d.m.Hardware, j.root)
	if err != nil {
		return none, err
	}
	consumer, registered, err := recordedConsumer(j, r)
	if err != nil {
		return none, err
	}
	retainRoot := d.m.Hardware.RootDisk.OnRemoval == "" || d.m.Hardware.RootDisk.OnRemoval == "retain"
	if retainRoot {
		j.values = maps.Clone(j.values)
		j.values["releaseAccess"] = true
	}
	if (retainRoot && !releasedAccess(d.journal(), s, r)) || (registered && (r.RetirementID == "" || !withdrawn(d.journal(), s, r))) {
		pending := engine.Observation{State: "present", Verified: true, Identity: r.Identity, Pin: digest([]string{j.hash, consumer.UID, consumer.Name})}
		// Only a retirement that started the machine itself may find it on.
		if r.RetirementID == "" {
			if h.power != "Off" || write {
				return none, retirementBlocked
			}
			return pending, nil
		}
		if !write {
			return pending, nil
		}
		control := Control{local: d.run, driver: h, step: s, record: r, owner: d.active.ID, name: d.name}
		if err = d.unregisterInstalled(ctx, s, r, j, consumer, control, h.power == "On"); err != nil {
			return none, err
		}
		if proof, err = h.inspect(ctx, s); err != nil || proof.Identity() != r.Identity || h.power != "Off" {
			return none, retirementBlocked
		}
	}
	if len(targets) == 0 {
		if h.power != "Off" {
			return none, retirementBlocked
		}
		// Retained disks are left in place. Cleanup releases the claim.
		return engine.Observation{State: "absent", Stopped: true}, nil
	}
	source := object{}
	for _, k := range []string{"identity", "address", "bootMedia", "installerArguments", "target", "placement", "fleetKeyRef", "servedRoot"} {
		source[k] = j.request[k]
	}
	if target, ok := j.request["target"].(object); ok {
		if controller, ok := target["controller"].(object); ok {
			target, controller = maps.Clone(target), maps.Clone(controller)
			controller["virtualMedia"], target["controller"] = h.mediaTrust(), controller
			source["target"] = target
		}
	}
	req := object{"version": "physical-erase-v1", "network": j.boot, "deadlineSeconds": 14400, "source": source, "publication": j.request["private"], "original": object{"block": s.ID, "digest": j.hash, "installer": "anaconda"}, "root": object{"serialNumber": j.root.Serial, "wwn": j.root.WWN}, "targets": targets}
	hash := digest(req)
	pending := engine.Observation{State: "present", Verified: true, Identity: r.Identity, Pin: hash}
	if r.RetirementID == "" {
		if h.power != "Off" || write {
			return none, retirementBlocked
		}
		return pending, nil
	}
	lineage := r.RetirementID + "/" + d.name + "/1"
	values := object{"originalAttempt": lineage, "applyOperation": r.Creator, "rootWWNBase64": base64.StdEncoding.EncodeToString([]byte(j.root.WWN)), "pinnedUUIDBase64": j.values["uuid"], "authorizedKey": j.values["authorizedKey"], "bootMediaPath": j.values["bootMediaPath"]}
	parts := map[string][]byte{}
	for _, k := range []string{"controllerUser", "controllerPassword", "controllerCA", "fleetIdentity", "artifactCertificate"} {
		if v := j.parts[k]; len(v) > 0 {
			parts[k] = v
		}
	}
	paths, cleanup, err := runner.Lend(parts)
	if err != nil {
		return none, err
	}
	defer cleanup()
	const p = "bootwright_physical_erase_"
	book := "managedos/erase_observe.yml"
	if write {
		book = "managedos/erase_destroy.yml"
	}
	play, err := runner.BookFor(book)
	if err != nil {
		return none, err
	}
	raw, err := d.run.Local(ctx, play, object{p + "request": req, p + "digest": hash, p + "material": paths, p + "values": values})
	if err != nil {
		return none, err
	}
	complete, err := verifyErasure(raw, hash, lineage, proof.UUID, proof.Addresses, targets)
	if err != nil {
		return none, err
	}
	if !complete {
		return pending, nil
	}
	after, err := h.inspect(ctx, s)
	if err != nil || after.Identity() != r.Identity || h.power != "Off" {
		return none, incompleteErase
	}
	if write {
		if err = d.journal().SaveOutputs(s.ID+"/erase", r.RetirementID, map[string][]byte{"owner": []byte(eraseOwner(r)), "receipt": raw}); err != nil {
			return none, err
		}
	} else {
		saved, e := d.journal().Outputs(s.ID+"/erase", r.RetirementID)
		if e != nil {
			return none, e
		}
		if string(saved["owner"]) != eraseOwner(r) {
			return pending, nil
		}
	}
	return engine.Observation{State: "absent", Stopped: true, Pin: hash}, nil
}
