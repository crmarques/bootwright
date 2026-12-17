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

const pendingState = "state-pending"

type driveStatus struct{ State, Health, Rollup string }

func (s driveStatus) pending() bool {
	return (s.State == "missing" || s.State == "StandbyOffline") && (s.Health == "OK" || s.Health == "missing") && (s.Rollup == "OK" || s.Rollup == "missing")
}

var deferrableEvidence = map[string]string{
	"protocol-unproved":       "protocol not reported as SAS, SATA or NVMe",
	"media-unproved":          "media type not reported as HDD, SSD or SMR",
	"chassis-link-missing":    "system chassis link missing",
	"chassis-reverse-missing": "no system chassis lists the drive",
}

var unidentifiedEvidence = map[string]string{
	"identity-unproved": "drive identity not reported",
	"capacity-unproved": "drive capacity not reported",
}

var contradictingEvidence = map[string]string{
	"removable-true":         "removable media",
	"removable-unrecognized": "unrecognized removable flag",
	"network-attached":       "network-attached drive",
	"protocol-nonlocal":      "network or removable protocol",
	"chassis-link-conflict":  "drive chassis link conflicts with the system",
	"chassis-link-ambiguous": "drive listed by more than one chassis",
}

// Unproved evidence may defer to Linux; a contradiction is only ever a refusal.
func validFixedEvidence(issue string, values []string) bool {
	if len(values) == 0 {
		return true
	}
	if issue == "state" {
		return slices.Equal(values, []string{"identity-unproved"})
	}
	if (issue != pendingState && issue != "fixed") || len(values) > len(deferrableEvidence)+len(unidentifiedEvidence)+len(contradictingEvidence) {
		return false
	}
	seen := map[string]bool{}
	for _, value := range values {
		_, deferrable := deferrableEvidence[value]
		_, unidentified := unidentifiedEvidence[value]
		_, contradicting := contradictingEvidence[value]
		if seen[value] || !deferrable && !(issue == pendingState && unidentified) && (issue == pendingState || !contradicting) {
			return false
		}
		seen[value] = true
	}
	return true
}

// A cold drive without identity is counted only with its reason.
func validUnidentified(issue string, values []string, count int) bool {
	named := issue == pendingState && slices.ContainsFunc(values, func(value string) bool { _, ok := unidentifiedEvidence[value]; return ok })
	return count >= 0 && count <= 256 && (count > 0) == named
}

func (d *physical) inventoryProblem() string {
	reason := inventoryProblem(d.diskIssue)
	if d.diskIssue == "state" && d.power == "On" && validFixedEvidence(d.diskIssue, d.fixedEvidence) && len(d.fixedEvidence) > 0 {
		reason += ". Power the machine off; a powered-off inventory is confirmed by a RAM-only Linux boot"
	} else if validFixedEvidence(d.diskIssue, d.fixedEvidence) && len(d.fixedEvidence) > 0 {
		phrases := make([]string, 0, len(d.fixedEvidence))
		for _, value := range d.fixedEvidence {
			phrase, ok := deferrableEvidence[value]
			if !ok {
				phrase, ok = unidentifiedEvidence[value]
			}
			if !ok {
				phrase = contradictingEvidence[value]
			}
			phrases = append(phrases, phrase)
		}
		evidence := strings.Join(phrases, ", ")
		if d.diskIssue == pendingState {
			reason = "The powered-off drive inventory needs Linux confirmation of fixed local drives: " + evidence
		} else {
			reason = "Redfish did not confirm fixed drives: " + evidence + ". Check media type, protocol and system and drive chassis links"
		}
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
	if err != nil && d.diskIssue == pendingState {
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
	if target.diskIssue == pendingState {
		return none, fmt.Errorf("machines.discovery-unavailable: %s. Verify every declared root and data disk against the reported identities and capacities before discovery", target.inventoryProblem())
	}
	if len(target.disks) == 0 {
		reason := target.inventoryProblem()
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
		inspection.Disks = append(inspection.Disks, inspectedDisk{LinuxProof: d.linuxProof, LinuxIssue: d.diskIssue, DiskProof: d.diskProof, VolumeProof: disk.VolumeProof, Serial: disk.Serial, WWN: disk.WWN, Model: disk.Model, Size: disk.Size})
	}
	return inspection.matchRoot(hw)
}

// Only fixed descriptions may cross the adapter boundary.
func inventoryProblem(issue string) string {
	switch issue {
	case "fixed":
		return "Redfish did not confirm fixed drives. Check media type, protocol and system and drive chassis links"
	case "available":
		return "Redfish Drive.HotspareType identifies a spare. Check the spare assignment with machine bmc info"
	case "spare-type":
		return "Redfish returned an unrecognized Drive.HotspareType. Check the drive assignment and controller firmware"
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
	case pendingState:
		return "The powered-off drive inventory needs Linux confirmation"
	case "drive-health":
		return "Redfish reported a drive health issue or predicted failure. Check the storage controller before retrying"
	case "state":
		return "Redfish could not verify an available drive. Check the drive state and any pending controller operations"
	case "incomplete":
		return "Redfish returned an incomplete or paginated storage collection. Check inventory counts and pagination"
	case "storage":
		return "Redfish Storage is incomplete or unsupported. Check direct drives, logical volumes and identifiers"
	default:
		return "Redfish did not supply a complete disk inventory"
	}
}
