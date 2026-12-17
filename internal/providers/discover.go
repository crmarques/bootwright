package providers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type Drive struct {
	VolumeProof string `json:"volumeProof,omitempty"`
	Serial      string `json:"serialNumber"`
	WWN         string `json:"wwn,omitempty"`
	Model       string `json:"model,omitempty"`
	Size        int64  `json:"sizeBytes"`
}

// Redfish could not prove the drives, so the Linux inventory decides (DEC-140).
const linuxRequired = "linux-required"

type driveStatus struct{ State, Health, Rollup string }

var unprovedEvidence = map[string]string{
	"identity-unproved":  "no usable drive serial number or WWN",
	"capacity-unproved":  "no usable drive capacity",
	"state-unproved":     "drive state not reported as Enabled",
	"health-unproved":    "drive health not reported as OK",
	"spare-unproved":     "unrecognized hot spare designation",
	"protocol-unproved":  "protocol not reported as SAS, SATA or NVMe",
	"media-unproved":     "media type not reported as HDD, SSD or SMR",
	"chassis-unproved":   "no chassis link to the system",
	"removable-unproved": "unrecognized removable flag",
	"volume-unproved":    "logical volume not proved",
	"storage-unproved":   "storage collection incomplete or unsupported",
	"drives-unproved":    "no present drive reported",
}

var contradictingEvidence = map[string]string{
	"removable-true":         "removable media",
	"network-attached":       "network-attached drive",
	"protocol-nonlocal":      "network or removable protocol",
	"chassis-link-conflict":  "drive chassis link conflicts with the system",
	"chassis-link-ambiguous": "drive listed by more than one chassis",
}

// Unproved evidence names why Linux decides; a contradiction names a refusal.
func validDriveEvidence(issue string, values []string) bool {
	vocabulary := map[string]map[string]string{linuxRequired: unprovedEvidence, "fixed": contradictingEvidence}[issue]
	if len(values) == 0 {
		return issue != linuxRequired
	}
	if len(values) > len(vocabulary) {
		return false
	}
	seen := map[string]bool{}
	for _, value := range values {
		if _, ok := vocabulary[value]; !ok || seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

func validDiskIssue(issue string) bool {
	switch issue {
	case "", linuxRequired, "fixed", "available", "drive-health", "volume-health":
		return true
	}
	return false
}

func (d *physical) inventoryProblem() string {
	reason := inventoryProblem(d.diskIssue)
	if validDriveEvidence(d.diskIssue, d.driveEvidence) && len(d.driveEvidence) > 0 {
		phrases := make([]string, 0, len(d.driveEvidence))
		for _, value := range d.driveEvidence {
			phrase, ok := unprovedEvidence[value]
			if !ok || d.diskIssue != linuxRequired {
				phrase = contradictingEvidence[value]
			}
			phrases = append(phrases, phrase)
		}
		reason += ": " + strings.Join(phrases, ", ")
	}
	if d.driveStatus == (driveStatus{}) {
		return reason
	}
	safe := func(value string) string {
		switch value {
		case "Enabled", "StandbyOffline", "StandbySpare", "Disabled", "UnavailableOffline", "Starting", "Deferring", "Quiesced", "Updating", "Testing", "InTest", "Qualified", "Discovery", "Quiescing", "missing", "OK", "Critical", "Warning":
			return value
		}
		return "unrecognized"
	}
	s := d.driveStatus
	return fmt.Sprintf("%s (power %s, Drive.Status.State %s, Health %s, HealthRollup %s)", reason, d.power, safe(s.State), safe(s.Health), safe(s.Rollup))
}

type Inventory struct {
	Note                    string   `json:"note,omitempty"`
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
	undeclared              int
}

// PrepareDiscovery performs only reads, including when a boot will be required.
func PrepareDiscovery(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, name string, spec *api.MachineSpec, host *api.BareMetalHostSpec, local runner.LocalRunner, run engine.Execution) (Inventory, *InventoryBoot, error) {
	if spec == nil || spec.Hardware == nil || spec.Hardware.RootDisk == nil {
		return Inventory{}, nil, errors.New("machines.discovery-unavailable: declare a bare-metal host and root disk")
	}
	control, err := physicalControl(store, active, name, spec, host, local, run, errors.New("machines.discovery-unavailable"))
	if err != nil {
		return Inventory{}, nil, err
	}
	d := control.bare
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
	result, boot, err := rt.planInventory(name, spec, control, d, run.State)
	if err != nil {
		return Inventory{}, nil, fmt.Errorf("%w. %s", err, d.inventoryProblem())
	}
	return result, boot, err
}

func (m *Control) discover(ctx context.Context, hw *api.MachineHardware) (Inventory, error) {
	var none Inventory
	d := m.bare
	if d == nil {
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
	switch reason := target.inventoryProblem(); {
	case target.diskIssue != "" && target.diskIssue != linuxRequired:
		return none, fmt.Errorf("machines.discovery-unavailable: %s. A Linux report cannot override conflicting hardware evidence", reason)
	case target.diskIssue == linuxRequired && hw.OverwritesRoot():
		return none, fmt.Errorf("machines.discovery-unavailable: %s. The RAM-only Linux inventory decides", reason)
	case target.diskIssue == linuxRequired:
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
		target.disks = nil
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
		inspection.Disks = append(inspection.Disks, inspectedDisk{LinuxProof: d.linuxProof, VolumeProof: disk.VolumeProof, Serial: disk.Serial, WWN: disk.WWN, Model: disk.Model, Size: disk.Size})
	}
	return inspection.matchRoot(hw)
}

// Only fixed descriptions may cross the adapter boundary.
func inventoryProblem(issue string) string {
	switch issue {
	case linuxRequired:
		return "Redfish did not prove the drive inventory"
	case "fixed":
		return "Redfish reports a drive that is not a fixed local drive"
	case "available":
		return "Redfish Drive.HotspareType identifies a spare. Check the spare assignment with machine bmc info"
	case "drive-health":
		return "Redfish reported a critical drive health or a predicted failure. Check the storage controller before retrying"
	case "volume-health":
		return "Redfish reported a critical RAID volume or member health or a predicted failure. Check the storage controller before retrying"
	case "":
		return "The Redfish drive inventory does not select the declared root and data disks"
	default:
		return "Redfish did not supply a complete disk inventory"
	}
}
