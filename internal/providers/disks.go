package providers

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

// Recheck the inspection even when the consent preview had to defer the
// installer until a preceding claim or credential was ready.
func (d *physical) root(owner, name, claim string, hw *api.MachineHardware) (inspectedDisk, error) {
	disk, err := rootProof(owner, name, claim, hw)
	if err != nil || !d.acceptsRoot(claim, disk) {
		return inspectedDisk{}, diskUnproved
	}
	return disk, nil
}
func (d *physical) acceptsRoot(claim string, disk inspectedDisk) bool {
	return d.reviewedRoot == "" || d.reviewedRoot == digest([]any{claim, disk})
}
func (d *physical) approveRoot(disk inspectedDisk, consumer string) object {
	d.reviewedRoot = digest([]any{d.proof.Identity(), disk})
	return object{"class": "data-loss", "object": d.proof.Machine, "consumer": consumer, "identity": d.reviewedRoot, "machineUUID": d.proof.UUID, "macAddresses": slices.Clone(d.proof.Addresses), "serialNumber": disk.Serial, "wwn": disk.WWN, "sizeBytes": disk.Size, "action": "install"}
}
func (d *physical) review(name, consumer string, hw *api.MachineHardware) (object, error) {
	if d.proof.UUID == "" || d.claim.Machine != "Machine/"+name {
		return nil, diskUnproved
	}
	disk, err := d.root(d.proof.Context, name, d.proof.Identity(), hw)
	if err != nil {
		return nil, err
	}
	return d.approveRoot(disk, consumer), nil
}

func (d workerJoin) diskEffects(review diskReview, decision engine.Decision) ([]object, error) {
	if review.records[decision.Step].Creator != "" {
		return nil, nil
	}
	effect, err := d.host.review(d.node.spec.MachineRef, decision.Step, d.node.machine.Hardware)
	if err != nil {
		return nil, err
	}
	effect["action"] = "join"
	return []object{effect}, nil
}

func (d osInstall) diskEffects(review diskReview, decision engine.Decision) ([]object, error) {
	if d.guest != nil {
		alloc := d.steps[decision.Step+"/allocate"]
		rec := review.records[alloc.ID]
		if alloc.Request == "" || rec.Outcome != "" && (rec.Outcome != "done" || rec.Identity == "" || rec.Request != alloc.Request) {
			return nil, diskUnproved
		}
		return []object{{"class": "data-loss", "object": decision.Step, "action": "enroll", "allocation": alloc.Request, "identity": rec.Identity, "receipts": rec.Receipts, "pending": rec.Outcome == ""}}, nil
	}
	effect, err := d.hardware.review(d.name, decision.Step, d.m.Hardware)
	if err != nil {
		return nil, err
	}
	return []object{effect}, nil
}

func (d clusterInstall) diskEffects(review diskReview, decision engine.Decision) ([]object, error) {
	var effects []object
	if decision.Continuation == "wait" || decision.Continuation == "cleanup" {
		return nil, nil
	}
	if r := review.records[decision.Step]; r.Attempt > 0 && len(d.op.Rebuilds[d.name].Steps) > 0 {
		clean, err := d.active.Outputs(decision.Step+"/clean", installAttempt(r))
		if err != nil {
			return nil, err
		}
		if len(clean) > 0 && string(clean["pin"]) == r.ApprovedPin {
			return nil, nil
		}
	}
	for _, n := range d.spec.Nodes {
		id := "Machine/" + n.MachineRef
		m := d.index[id].Spec.(*api.MachineSpec)
		switch target := review.drivers[id].(type) {
		case *physical:
			effect, err := target.review(n.MachineRef, decision.Step, m.Hardware)
			if err != nil {
				return nil, err
			}
			effects = append(effects, effect)
		case *sphereVM, *virtMachine:
			s := d.steps[id]
			parent := d.steps["MachineProvider/"+m.Hardware.ProviderRef]
			if s.Request == "" || parent.Request == "" {
				return nil, diskUnproved
			}
			rec := review.records[id]
			effect := object{"class": "data-loss", "action": "install", "object": id, "consumer": decision.Step, "request": s.Request, "provider": parent.ID, "providerRequest": parent.Request}
			if rec.Outcome == "done" {
				if rec.Identity == "" || len(rec.Receipts) == 0 {
					return nil, diskUnproved
				}
				effect["identity"], effect["receipts"] = rec.Identity, rec.Receipts
			} else {
				if rec.Outcome != "" {
					return nil, diskUnproved
				}
				effect["identity"], effect["pending"] = digest([]string{d.active.ID, s.ID, s.Request, parent.Request}), true
			}
			effects = append(effects, effect)
		default:
			return nil, diskUnproved
		}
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
		if m.Hardware == nil || len(m.Hardware.DataDisks) == 0 {
			continue
		}
		target, ok := review.drivers[id].(osInstall)
		if !ok || target.hardware == nil || target.hardware.proof.UUID == "" {
			return nil, diskUnproved
		}
		claim := target.hardware.proof
		for _, disk := range m.Hardware.DataDisks {
			effects = append(effects, object{"class": "data-loss", "action": "initialize-osd", "object": id, "consumer": decision.Step, "identity": digest([]any{claim.Identity(), disk}), "machineUUID": claim.UUID, "macAddresses": slices.Clone(claim.Addresses), "serialNumber": disk.SerialNumber, "wwn": disk.WWN, "sizeBytes": disk.SizeBytes})
		}
	}
	return effects, nil
}
