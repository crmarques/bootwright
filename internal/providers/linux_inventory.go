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
	"github.com/crmarques/bootwright/internal/workspace"
)

const inventoryVersion = "os-disk-discovery-v1"

var invalidInventory = errors.New("machines.discovery-unavailable: could not verify Linux inventory, request identity or media cleanup")
var staleInventory = errors.New("machines.discovery-unavailable: the Linux inventory expired. Repeat machine discover for a fresh inspection")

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
	Storage      string              `json:"storage"`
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

// Unknown hardware, a conflicting selector or an unhealthy array cannot
// trigger a boot. A healthy logical unit may omit its OS-visible serial.
func (d *physical) needsLinux(hw *api.MachineHardware) bool {
	if hw == nil || hw.RootDisk == nil {
		return false
	}
	if d.diskIssue == pendingState {
		if !d.driveStatus.pending() || d.diskProof == "" || d.power != "Off" {
			return false
		}
		if hw.OverwritesRoot() && len(d.disks)+d.unidentified != 1+len(hw.DataDisks) && len(d.disks)+d.unidentified != 0 {
			return false
		}
		if len(d.disks) == 0 || d.unidentified > 0 {
			return true
		}
		if _, err := d.selectDrive(hw); err == nil {
			return true
		}
		// A known volume may still need its OS serial checked below.
	}
	if len(d.disks) == 0 {
		switch d.diskIssue {
		case "storage-link", "empty", "drives":
			return true
		}
		return false
	}
	root := hw.RootDisk
	for _, drive := range d.disks {
		if drive.VolumeProof != "" {
			if root.SerialNumber == "" || drive.Serial != "" || len(d.disks) != 1+len(hw.DataDisks) {
				return false
			}
			// Verify everything the BMC can prove before requesting a boot.
			// Final admission checks the original selectors without this copy.
			projected, volume := *hw, *root
			volume.SerialNumber = ""
			projected.RootDisk = &volume
			selected, err := d.selectDrive(&projected)
			return err == nil && selected.validVolume()
		}
	}
	return false
}

func (d *physical) storageIdentity() string {
	return digest([]any{d.diskIssue, d.diskProof, d.disks, d.unidentified})
}

func (b inventoryBinding) matches(d *physical, active workspace.Context, commit string) bool {
	return b.Context == active.Name && b.Owner == active.ID && b.Machine == strings.TrimPrefix(d.proof.Machine, "Machine/") &&
		b.SystemSerial == d.proof.Serial && b.Tool == ansible.Digest() && b.Claim == d.proof.Identity() && b.Commit == commit && b.Storage == d.storageIdentity() &&
		b.UUID == strings.ToLower(d.proof.UUID) && slices.Equal(b.MACs, d.proof.Addresses)
}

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
	if hw.OverwritesRoot() && len(r.Disks) != 1+len(hw.DataDisks) {
		return none, errors.New("machines.disk-ambiguous: Linux must see exactly the declared root and data disks")
	}
	counted := len(d.disks) + d.unidentified
	if counted > 0 && len(r.Disks) != counted {
		return none, invalidInventory
	}
	matched := make([]int, len(d.disks))
	unmatched := 0
	drives := make([]Drive, 0, len(r.Disks))
	for _, disk := range r.Disks {
		if !disk.Fixed || !disk.Whole || !disk.Writable || disk.Hidden || disk.Transport != "scsi" && disk.Transport != "nvme" ||
			!diskid.ValidSize(disk.Size) || !diskid.ValidSerial(disk.Serial) || disk.WWN != "" && !diskid.ValidWWN(disk.WWN) || disk.VolumeProof != "" {
			return none, invalidInventory
		}
		if counted > 0 {
			matches, shared := 0, false
			for i, live := range d.disks {
				if live.Size == disk.Size && (live.WWN == "" || live.WWN == disk.WWN) && (live.Serial == disk.Serial || live.VolumeProof != "" && live.Serial == "") {
					disk.VolumeProof = live.VolumeProof
					matched[i]++
					matches++
				}
				shared = shared || live.Serial != "" && live.Serial == disk.Serial || live.WWN != "" && live.WWN == disk.WWN
			}
			// Only a disk that shares no identity with an identified drive can stand for an unidentified one.
			if matches == 0 && !shared && d.unidentified > 0 {
				unmatched++
			} else if matches != 1 {
				return none, errors.New("machines.disk-ambiguous: Linux disk identities conflict with Redfish")
			}
		}
		drives = append(drives, disk.Drive)
	}
	if unmatched != d.unidentified || slices.ContainsFunc(matched, func(n int) bool { return n != 1 }) {
		return none, errors.New("machines.disk-ambiguous: Linux disk identities conflict with Redfish")
	}
	verified := *d
	verified.disks = drives
	verified.linuxProof = digest(e)
	selected, err := verified.selectDrive(hw)
	if err != nil || selected.WWN == "" && hw.OverwritesRoot() {
		return none, errors.New("machines.disk-ambiguous: Linux did not verify the exact declared root and data disk identities and capacities")
	}
	root := Drive{WWN: selected.WWN, Serial: selected.Serial, Size: selected.Size, Model: selected.Model, VolumeProof: selected.VolumeProof}
	return Inventory{Source: "Linux", Machine: b.Machine, UUID: d.proof.UUID, MACs: slices.Clone(d.proof.Addresses), Serial: d.proof.Serial, Claim: b.Claim, Power: d.power, Root: root, Drives: drives, RequiresBlankInspection: !hw.OverwritesRoot()}, nil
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
		inv, err := r.Evidence.verify(r.Binding, d.hardware, d, time.Now())
		if err != nil && !errors.Is(err, staleInventory) {
			return inspectionProblem(err.Error())
		}
		if err == nil {
			d.disks = inv.Drives
			d.linuxProof = digest(*r.Evidence)
			return nil
		}
	}
	reason := d.inventoryProblem()
	if len(d.disks) > 0 && d.diskIssue == "" {
		reason = "Redfish verified the RAID volume but lacks its OS-visible serial number"
	}
	return inspectionProblem(fmt.Sprintf("%s. Review a RAM-only Linux inventory boot with bootwright machine discover --context %s --name %s --dry-run, then repeat with --yes", reason, d.active.Name, name))
}
