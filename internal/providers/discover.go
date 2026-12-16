package providers

import (
	"context"
	"errors"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type Drive struct {
	Serial string `json:"serialNumber"`
	WWN    string `json:"wwn,omitempty"`
	Model  string `json:"model,omitempty"`
	Size   int64  `json:"sizeBytes"`
}
type Inventory struct {
	Source                  string   `json:"source"`
	RequiresBlankInspection bool     `json:"requiresBlankInspection"`
	Machine                 string   `json:"machine"`
	UUID                    string   `json:"uuid"`
	MACs                    []string `json:"macs"`
	Serial                  string   `json:"serialNumber"`
	Claim                   string   `json:"claim"`
	Power                   string   `json:"power"`
	Drives                  []Drive  `json:"drives"`
	Root                    Drive    `json:"rootDisk"`
}

// Discover only requests controller reads. A drive inventory provides no
// evidence that writing a disk would be safe.
func Discover(ctx context.Context, run engine.Execution, name string, hw *api.MachineHardware) (Inventory, error) {
	var none Inventory
	id := "Machine/" + name
	var target physical
	switch d := run.Drivers[id].(type) {
	case *physical:
		target = *d
	case osInstall:
		if d.hardware == nil {
			return none, diskUnproved
		}
		target = *d.hardware
	default:
		return none, errors.New("machines.discovery-unavailable")
	}
	i := slices.IndexFunc(run.Operation.Plan.Steps, func(s plan.Step) bool { return s.ID == id })
	if i < 0 {
		return none, diskUnproved
	}
	source := "Redfish"
	target.readDisks = true
	rec := run.State.Records[id]
	step := run.Operation.Plan.Steps[i]
	_, err := target.Observe(ctx, step, rec)
	if err != nil || len(target.disks) == 0 {
		if hw.OverwritesRoot() {
			if err != nil {
				return none, err
			}
			return none, errors.New("machines.discovery-unavailable: root overwrite requires complete live Redfish disk inventory")
		}
		// The management controller must still prove the host independently.
		target.readDisks = false
		if _, e := target.Observe(ctx, step, rec); e != nil {
			return none, e
		}
		proof, e := inspectionFor(target.proof.Context, name)
		if e != nil || target.power != "Off" {
			return none, errors.New("machines.discovery-unavailable")
		}
		if _, e = proof.selectRoot(time.Now(), target.proof.Identity(), hw); e != nil {
			return none, e
		}
		source = "inspection"
		target.disks = nil
		for _, disk := range proof.Disks {
			target.disks = append(target.disks, Drive{disk.Serial, disk.WWN, disk.Model, disk.Size})
		}
	}
	selected, err := target.selectDrive(hw)
	if err != nil {
		return none, errors.New("machines.disk-ambiguous")
	}
	for _, receipt := range rec.Receipts {
		if receipt.Kind == "RootDisk" && (receipt.Name != selected.Serial || receipt.UID != selected.WWN) {
			return none, diagnostics.ErrIdentityMismatch
		}
	}
	root := Drive{selected.Serial, selected.WWN, selected.Model, selected.Size}
	return Inventory{Source: source, Machine: name, UUID: target.proof.UUID, MACs: slices.Clone(target.proof.Addresses),
		Serial: target.proof.Serial, Claim: target.proof.Identity(), Power: target.power, Drives: target.disks, Root: root,
		RequiresBlankInspection: !hw.OverwritesRoot()}, nil
}

// Redfish proves disk identity only. Never mark these disks blank.
func (d *physical) selectDrive(hw *api.MachineHardware) (inspectedDisk, error) {
	if len(d.disks) == 0 || len(d.disks) > 256 {
		return inspectedDisk{}, diskUnproved
	}
	var inspection rootInspection
	for _, disk := range d.disks {
		inspection.Disks = append(inspection.Disks, inspectedDisk{Serial: disk.Serial, WWN: disk.WWN, Model: disk.Model, Size: disk.Size})
	}
	return inspection.matchRoot(hw)
}
