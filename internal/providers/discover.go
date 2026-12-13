package providers

import (
	"context"
	"errors"
	"slices"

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
	Machine string  `json:"machine"`
	UUID    string  `json:"uuid"`
	Serial  string  `json:"serialNumber"`
	Claim   string  `json:"claim"`
	Power   string  `json:"power"`
	Drives  []Drive `json:"drives"`
	Root    Drive   `json:"rootDisk"`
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
		target = *d.hardware
	default:
		return none, errors.New("machines.discovery-unavailable")
	}
	i := slices.IndexFunc(run.Operation.Plan.Steps, func(s plan.Step) bool { return s.ID == id })
	if i < 0 {
		return none, diskUnproved
	}
	target.readDisks = true
	rec := run.State.Records[id]
	if _, err := target.Observe(ctx, run.Operation.Plan.Steps[i], rec); err != nil {
		return none, err
	}
	if len(target.disks) == 0 || len(target.disks) > 256 {
		return none, errors.New("machines.discovery-unavailable")
	}
	var inspection rootInspection
	for _, disk := range target.disks {
		inspection.Disks = append(inspection.Disks, inspectedDisk{Serial: disk.Serial, WWN: disk.WWN, Model: disk.Model, Size: disk.Size})
	}
	selected, err := inspection.matchRoot(hw)
	if err != nil {
		return none, errors.New("machines.disk-ambiguous")
	}
	for _, receipt := range rec.Receipts {
		if receipt.Kind == "RootDisk" && (receipt.Name != selected.Serial || receipt.UID != selected.WWN) {
			return none, diagnostics.ErrIdentityMismatch
		}
	}
	root := Drive{selected.Serial, selected.WWN, selected.Model, selected.Size}
	return Inventory{name, target.proof.UUID, target.proof.Serial, target.proof.Identity(), target.power, target.disks, root}, nil
}
