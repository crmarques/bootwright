package providers

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/ansible"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diskid"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

const inventoryVersion = "os-disk-discovery-v1"

var invalidInventory = errors.New("machines.discovery-unavailable: could not verify Linux inventory, request identity or media cleanup")
var staleInventory = errors.New("machines.discovery-unavailable: the Linux inventory expired. Run bootwright apply to boot the inventory again")

type inventoryBinding struct {
	Context      string              `json:"context"`
	Owner        string              `json:"incarnation"`
	Machine      string              `json:"machine"`
	Operation    string              `json:"operation"`
	Attempt      string              `json:"attempt"`
	Request      string              `json:"requestDigest"`
	Media        string              `json:"mediaSHA256"`
	Image        string              `json:"imageRef"`
	Server       api.ServerReference `json:"artifactServer"`
	Tool         string              `json:"toolDigest"`
	Nonce        string              `json:"nonce"`
	UUID         string              `json:"uuid"`
	SystemSerial string              `json:"systemSerial"`
	MACs         []string            `json:"macs"`
	Commit       string              `json:"commit"`
	Claim        string              `json:"claim"`
}

type linuxDisk struct {
	Drive
	Whole, Fixed, Writable, Hidden bool
	Transport                      string
}

type bootEvidence struct {
	Version, Request   string
	Completed, Cleaned bool
	Started            int64 `json:"bootStartedAt"`
	Report             struct {
		Version, Source string
		Binding         inventoryBinding
		Disks           []linuxDisk
	}
}

// Redfish is only a shortcut (DEC-140): Linux decides unless a qualified
// inventory selects every declared disk. A contradiction never boots.
func (d *physical) needsLinux(hw *api.MachineHardware) bool {
	if hw == nil || hw.RootDisk == nil {
		return false
	}
	switch d.diskIssue {
	case linuxRequired:
		return true
	case "":
		_, err := d.selectDrive(hw)
		return err != nil
	}
	return false
}

func (b inventoryBinding) matches(d *physical, active workspace.Context, commit string) bool {
	return b.Context == active.Name && b.Owner == active.ID && b.Machine == strings.TrimPrefix(d.proof.Machine, "Machine/") &&
		b.SystemSerial == d.proof.Serial && b.Tool == ansible.Digest() && b.Claim == d.proof.Identity() && b.Commit == commit &&
		b.UUID == strings.ToLower(d.proof.UUID) && slices.Equal(b.MACs, d.proof.Addresses)
}

func (disk linuxDisk) eligible() bool {
	return disk.Fixed && disk.Whole && disk.Writable && !disk.Hidden && (disk.Transport == "scsi" || disk.Transport == "nvme")
}

// The Linux report is authoritative. Only the declared disks must be fixed
// local disks, and Redfish may only contradict an identity it reported.
func (e bootEvidence) verify(b inventoryBinding, hw *api.MachineHardware, d *physical, now time.Time) (Inventory, error) {
	var none Inventory
	r := e.Report
	if e.Version != inventoryVersion || e.Request != b.Request || !e.Completed || !e.Cleaned || r.Version != "machine-disk-inventory-v1" || r.Source != "linux" ||
		digest(r.Binding) != digest(b) || len(r.Disks) == 0 || len(r.Disks) > 256 {
		return none, invalidInventory
	}
	if age := now.Sub(time.Unix(e.Started, 0)); age < 0 || age >= 30*time.Minute {
		return none, staleInventory
	}
	drives := make([]Drive, 0, len(r.Disks))
	reported := map[string]linuxDisk{}
	unnamed := map[string]bool{}
	var local []linuxDisk
	for _, disk := range r.Disks {
		if !diskid.ValidSize(disk.Size) || disk.Serial != "" && !diskid.ValidSerial(disk.Serial) || disk.WWN != "" && !diskid.ValidWWN(disk.WWN) || disk.VolumeProof != "" {
			return none, invalidInventory
		}
		for _, live := range d.disks {
			if (live.Serial != "" && live.Serial == disk.Serial || live.WWN != "" && live.WWN == disk.WWN) && live.Size != disk.Size {
				return none, ambiguousDisk("Linux shows a drive that Redfish identified with another size")
			}
		}
		if disk.eligible() {
			local = append(local, disk)
		}
		// A disk without a serial number cannot be selected; it may only not claim a declared WWN.
		if disk.Serial == "" {
			unnamed[disk.WWN] = true
			continue
		}
		reported[disk.Serial] = disk
		drives = append(drives, disk.Drive)
	}
	verified := *d
	verified.disks = drives
	verified.linuxProof = digest(e)
	selected, err := verified.selectDrive(hw)
	if err != nil || selected.WWN == "" && hw.OverwritesRoot() {
		return none, ambiguousDisk("Linux did not show exactly one disk for the declared root and each data disk identity and capacity")
	}
	declared := []string{selected.Serial}
	known := map[string]bool{selected.Serial: true}
	if unnamed[selected.WWN] && selected.WWN != "" {
		return none, ambiguousDisk("Linux did not show exactly one disk for the declared root and each data disk identity and capacity")
	}
	for _, disk := range hw.DataDisks {
		declared = append(declared, disk.SerialNumber)
		known[disk.SerialNumber] = true
		if disk.WWN != "" && unnamed[disk.WWN] {
			return none, ambiguousDisk("Linux did not show exactly one disk for the declared root and each data disk identity and capacity")
		}
	}
	for _, serial := range declared {
		if !reported[serial].eligible() {
			return none, errors.New("machines.discovery-unavailable: Linux shows a declared disk that is not a fixed, whole, writable local SCSI or NVMe disk")
		}
	}
	undeclared := 0
	for _, disk := range local {
		if disk.Serial == "" || !known[disk.Serial] {
			undeclared++
		}
	}
	root := Drive{WWN: selected.WWN, Serial: selected.Serial, Size: selected.Size, Model: selected.Model}
	return Inventory{Source: "Linux", Machine: b.Machine, UUID: d.proof.UUID, MACs: slices.Clone(d.proof.Addresses), Serial: d.proof.Serial, Claim: b.Claim, Power: d.power, Root: root, Drives: drives, RequiresBlankInspection: !hw.OverwritesRoot(), undeclared: undeclared}, nil
}

// Intent is persisted before the first BMC change. Only its matching
// successful completion may be used by apply.
type inventoryRecord struct {
	Binding  inventoryBinding
	Evidence *bootEvidence
}

func inventoryKey(name string) string { return "Machine/" + name + "/discovery" }
func latestInventory(active workspace.Context, name string) (inventoryRecord, error) {
	var record inventoryRecord
	ring, err := active.Keyring()
	if err != nil {
		return record, err
	}
	v := ring.Current("outputs/" + inventoryKey(name))
	if v.ID != "" && json.Unmarshal(v.Parts["inventory"], &record) != nil {
		return record, invalidInventory
	}
	return record, nil
}
func (r inventoryRecord) save(active workspace.Context) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	id := r.Binding.Operation
	if r.Evidence != nil {
		id += "/complete"
	}
	return active.SaveOutputs(inventoryKey(r.Binding.Machine), id, map[string][]byte{"inventory": data})
}

func (d *physical) admitLinux() error {
	name := strings.TrimPrefix(d.proof.Machine, "Machine/")
	r, err := latestInventory(d.active, name)
	if err != nil {
		return err
	}
	if r.Evidence != nil && r.Binding.matches(d, d.active, d.commit) {
		proof, now := digest(*r.Evidence), time.Now()
		if proof == d.admittedLinux && d.booted != nil && r.Binding.Operation != "" && d.booted(name) == r.Binding.Operation {
			now = time.Unix(r.Evidence.Started, 0)
		}
		inv, err := r.Evidence.verify(r.Binding, d.hardware, d, now)
		if err != nil && !errors.Is(err, staleInventory) {
			if mismatch, ok := ambiguous(err); ok {
				return mismatch
			}
			return inspectionProblem(err.Error())
		}
		if err == nil {
			d.disks = inv.Drives
			d.linuxProof, d.linuxUndeclared, d.admittedLinux = proof, inv.undeclared, proof
			return nil
		}
	}
	if d.inventoryPlanned {
		d.linuxPending = true
		return nil
	}
	return inspectionProblem(fmt.Sprintf("Machine/%s has no planned RAM-only Linux inventory: declare the MachineImage and ArtifactServer that serve it (MACHINES-48), then run bootwright apply --context %s. %s", name, d.active.Name, d.inventoryProblem()))
}

// pendingRoot is a root that the plan's inventory step has yet to prove.
func (d *physical) pendingRoot(name string) error {
	return fmt.Errorf("%w: the RAM-only Linux inventory of Machine/%s is missing or expired; the plan's inventory step boots it", engine.AwaitingInput, name)
}

// declaredRoot is the exact identity an overwrite Machine declares for its
// root, which a review approves before the Linux report exists.
func declaredRoot(hw *api.MachineHardware) object {
	root := hw.RootDisk
	disks := []object{}
	for _, disk := range hw.DataDisks {
		disks = append(disks, object{"serialNumber": disk.SerialNumber, "wwn": disk.WWN, "sizeBytes": disk.SizeBytes})
	}
	return object{"serialNumber": root.SerialNumber, "wwn": root.WWN, "sizeBytes": *root.SizeBytes, "dataDisks": disks}
}
