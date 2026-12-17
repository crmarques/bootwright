package providers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/workspace"
)

type Drive struct {
	VolumeProof string `json:"volumeProof,omitempty"`
	Serial      string `json:"serialNumber"`
	WWN         string `json:"wwn,omitempty"`
	Model       string `json:"model,omitempty"`
	Size        int64  `json:"sizeBytes"`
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

// PrepareDiscovery performs only reads, including when a boot will be required.
func PrepareDiscovery(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, name string, spec *api.MachineSpec, host *api.BareMetalHostSpec, local services.LocalRunner, run engine.Execution) (Inventory, *InventoryBoot, error) {
	if spec == nil || spec.Hardware == nil || spec.Hardware.RootDisk == nil {
		return Inventory{}, nil, errors.New("machines.discovery-unavailable: declare a bare-metal host and root disk")
	}
	control, err := physicalControl(store, active, name, spec, host, local, run, errors.New("machines.discovery-unavailable"))
	if err != nil {
		return Inventory{}, nil, err
	}
	d := control.driver.(*physical)
	d.discovery, d.readDisks = true, true
	if _, err = d.Observe(ctx, control.step, control.record); err != nil {
		return Inventory{}, nil, err
	}
	hw := spec.Hardware
	if !d.needsLinux(hw) {
		result, err := control.inventory(d, hw)
		return result, nil, err
	}
	if !hw.OverwritesRoot() {
		if result, err := control.inventory(d, hw); err == nil {
			return result, nil, nil
		}
	}
	rt := newRuntime(active, b, run.Operation)
	rt.store = store
	return rt.planInventory(name, spec, control, d, run.State)
}

func (m *Control) discover(ctx context.Context, hw *api.MachineHardware) (Inventory, error) {
	var none Inventory
	d, ok := m.driver.(*physical)
	if !ok || !m.directPhysical {
		return none, errors.New("machines.discovery-unavailable: expected a direct bare-metal host")
	}
	target := *d
	target.readDisks = true
	target.discovery = true
	if _, err := target.Observe(ctx, m.step, m.record); err != nil {
		return none, err
	}
	return m.inventory(&target, hw)
}
func (m *Control) inventory(target *physical, hw *api.MachineHardware) (Inventory, error) {
	var none Inventory
	source := "Redfish"
	if len(target.disks) == 0 {
		reason := inventoryProblem(target.diskIssue)
		if hw.OverwritesRoot() {
			return none, fmt.Errorf("machines.discovery-unavailable: %s. Resolve the reported storage issue before overwrite. A Linux report cannot override conflicting hardware evidence", reason)
		}
		if target.power != "Off" {
			return none, fmt.Errorf("machines.discovery-unavailable: %s. The machine must be powered off to use a trusted inspection", reason)
		}
		proof, err := inspectionFor(target.proof.Context, m.name)
		if err != nil {
			return none, fmt.Errorf("machines.discovery-unavailable: %s. %s — %s", reason, inspectionPath(target.proof.Context, m.name), inspectionNote(err))
		}
		if _, err = proof.selectRoot(time.Now(), target.proof.Identity(), hw); err != nil {
			return none, err
		}
		source = "inspection"
		for _, disk := range proof.Disks {
			target.disks = append(target.disks, Drive{Serial: disk.Serial, WWN: disk.WWN, Model: disk.Model, Size: disk.Size})
		}
	}
	selected, err := target.selectDrive(hw)
	if err != nil {
		if note := inspectionNote(err); note != "" {
			return none, fmt.Errorf("machines.disk-ambiguous: %s", note)
		}
		return none, errors.New("machines.disk-ambiguous: verify one unique root match and all declared data disk serials, WWNs and exact sizes")
	}
	for _, receipt := range m.record.Receipts {
		if receipt.Kind == "RootDisk" && (receipt.Name != selected.receiptName() || receipt.UID != selected.WWN) {
			return none, diagnostics.ErrIdentityMismatch
		}
	}
	root := Drive{Serial: selected.Serial, WWN: selected.WWN, Model: selected.Model, Size: selected.Size, VolumeProof: selected.VolumeProof}
	return Inventory{Source: source, Machine: m.name, UUID: target.proof.UUID, MACs: slices.Clone(target.proof.Addresses),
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
		inspection.Disks = append(inspection.Disks, inspectedDisk{LinuxProof: d.linuxProof, LinuxIssue: d.diskIssue, VolumeProof: disk.VolumeProof, Serial: disk.Serial, WWN: disk.WWN, Model: disk.Model, Size: disk.Size})
	}
	return inspection.matchRoot(hw)
}

// Only fixed descriptions may cross the adapter boundary.
func inventoryProblem(issue string) string {
	switch issue {
	case "fixed":
		return "Redfish did not confirm fixed drives. Check media type, protocol and system and drive chassis links"
	case "available":
		return "Redfish reported a disabled or spare drive"
	case "identity":
		return "Redfish returned invalid drive identity, model or capacity"
	case "volume":
		return "Verify one local RAID volume with an explicit RAID type, NAA WWN, exact capacity and links to its backing drives"
	case "volume-health":
		return "Redfish must report the RAID volume and its members as enabled and healthy"
	case "members":
		return "Redfish could not prove distinct local RAID members. Check controller drive links, serials and volume membership"
	case "naa":
		return "Redfish returned an invalid or ambiguous NAA disk identifier. Check Drive.Identifiers"
	case "empty":
		return "Redfish Storage returned no present drives. Check inventory availability with power off"
	case "storage-link":
		return "The Redfish ComputerSystem has no storage link. Check BMC firmware and storage inventory support"
	case "drives":
		return "A Redfish storage controller omitted its Drives list. Check the controller inventory and volume configuration"
	case "drive-type":
		return "A Redfish drive link did not return a Drive resource. Check the storage controller and BMC firmware"
	case "state":
		return "Redfish did not confirm a present drive state. Verify Drive.Status.State for all populated slots"
	case "incomplete":
		return "Redfish returned an incomplete or paginated storage collection. Check inventory counts and pagination"
	case "storage":
		return "Redfish Storage is incomplete or unsupported. Check direct drives, logical volumes and identifiers"
	default:
		return "Redfish did not supply a complete disk inventory"
	}
}
