package providers

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/diskid"
	"github.com/crmarques/bootwright/internal/protected"
)

var diskUnproved = diagnostics.ErrIsolationRequired

// Trusted inventory is independent of a blueprint and its recovery copy.
type rootInspection struct {
	Claim   string          `json:"claim"`
	Context string          `json:"context"`
	Checked time.Time       `json:"checked"`
	Expires time.Time       `json:"expires"`
	Disks   []inspectedDisk `json:"disks"`
	hash    string
}

type inspectedDisk struct {
	LinuxProof  string `json:"linuxProof,omitempty"`
	VolumeProof string `json:"volumeProof,omitempty"`
	Serial      string `json:"serialNumber"`
	WWN         string `json:"wwn"`
	Model       string `json:"model"`
	Size        int64  `json:"sizeBytes"`
	Blank       bool   `json:"blank"`
}

func (d inspectedDisk) validVolume() bool {
	proof, err := hex.DecodeString(d.VolumeProof)
	return err == nil && len(proof) == sha256.Size && d.Serial == "" && d.LinuxProof == "" && diskid.ValidWWN(d.WWN) && diskid.ValidSize(d.Size)
}

func (d inspectedDisk) receiptName() string {
	if d.validVolume() {
		return d.WWN
	}
	return d.Serial
}

// A root admitted from Linux carries the report digest, so the pre-boot
// check asks Redfish only for contradictions.
func (d inspectedDisk) selector() object {
	s := object{"sizeBytes": d.Size}
	switch {
	case d.LinuxProof != "":
		s["linuxProof"], s["serialNumber"] = d.LinuxProof, d.Serial
	case d.VolumeProof != "":
		s["volumeProof"] = d.VolumeProof
	default:
		s["serialNumber"] = d.Serial
	}
	if d.WWN != "" {
		s["wwn"] = d.WWN
	}
	return s
}

func (i rootInspection) selectRoot(now time.Time, claim string, hw *api.MachineHardware) (inspectedDisk, error) {
	if i.Claim != claim || claim == "" {
		return inspectedDisk{}, inspectionProblem("the inspection does not match the current hardware claim")
	}
	if i.Checked.IsZero() || !freshWithin(i.Checked, i.Expires, now, inspectionWindow) {
		return inspectedDisk{}, inspectionProblem("the inspection is expired or outside the 30-minute validity window")
	}
	if len(i.Disks) > 256 {
		return inspectedDisk{}, inspectionProblem("the inventory exceeds 256 disks")
	}
	for _, d := range i.Disks {
		if d.VolumeProof != "" || d.LinuxProof != "" {
			return inspectedDisk{}, diskUnproved
		}
	}
	disk, err := i.matchRoot(hw)
	if err != nil {
		return inspectedDisk{}, inspectionProblem("the inventory does not uniquely match the declared root and data disks")
	}
	if !disk.Blank {
		return inspectedDisk{}, inspectionProblem("the selected root disk is not attested blank. Stop and verify disk selection and data ownership")
	}
	return disk, nil
}

func (i rootInspection) matchRoot(hw *api.MachineHardware) (inspectedDisk, error) {
	var none inspectedDisk
	if hw == nil || hw.RootDisk == nil {
		return none, diskUnproved
	}
	var matched []inspectedDisk
	seen := map[string]bool{}
	serials := map[string]bool{}
	root := hw.RootDisk
	for _, v := range i.Disks {
		if v.VolumeProof != "" {
			if !v.validVolume() || !hw.OverwritesRoot() || (root.SerialNumber != "" && root.SerialNumber != v.Serial) || root.Discover != nil || root.WWN != v.WWN || root.SizeBytes == nil || *root.SizeBytes != v.Size || (root.OnRemoval != "" && root.OnRemoval != "retain") {
				return none, inspectionProblem("Local RAID requires the volume WWN and exact size, onInstall overwrite and onRemoval retain. Use Linux discovery to verify a volume serial. Never select a member SSD")
			}
		}
		if v.Size <= 0 || v.Serial == "" && v.VolumeProof == "" || strings.TrimSpace(v.Serial) != v.Serial || strings.ContainsAny(v.Serial+v.WWN, "\n\r\x00") || v.Serial != "" && seen[v.Serial] || v.WWN != "" && seen[v.WWN] {
			return none, diskUnproved
		}
		if v.Serial != "" {
			seen[v.Serial], serials[v.Serial] = true, true
		}
		if v.WWN != "" {
			seen[v.WWN] = true
		}
		data := false
		for _, disk := range hw.DataDisks {
			if disk.SerialNumber == v.Serial || disk.WWN != "" && disk.WWN == v.WWN {
				if disk.SerialNumber != v.Serial || disk.SizeBytes != v.Size || disk.WWN != "" && disk.WWN != v.WWN {
					return none, diskUnproved
				}
				data = true
			}
		}
		if data {
			continue
		}
		if root.WWN != "" && v.WWN != root.WWN || root.SerialNumber != "" && v.Serial != root.SerialNumber || root.SizeBytes != nil && *root.SizeBytes != v.Size {
			continue
		}
		if root.Discover != nil && root.Discover.Match != nil {
			match := root.Discover.Match
			if match.Model != "" && match.Model != v.Model || match.MinSizeBytes != nil && v.Size < *match.MinSizeBytes || match.MaxSizeBytes != nil && v.Size > *match.MaxSizeBytes {
				continue
			}
		}
		matched = append(matched, v)
	}
	for _, disk := range hw.DataDisks {
		if !serials[disk.SerialNumber] {
			return none, diskUnproved
		}
	}
	if len(matched) != 1 {
		return none, diskUnproved
	}
	return matched[0], nil
}

// Only fixed reasons and validated resource names may be displayed.
type inspectionProblem string

func (p inspectionProblem) Error() string { return string(diskUnproved) + ": " + string(p) }
func (p inspectionProblem) Unwrap() error { return diskUnproved }

// ambiguousDisk is a Linux report that does not match the declared disks
// (MACHINES-33): the disk identity is known and differs.
type ambiguousDisk string

func (p ambiguousDisk) Error() string { return string(diagnostics.ErrDiskAmbiguous) + ": " + string(p) }
func (p ambiguousDisk) Unwrap() error { return diagnostics.ErrDiskAmbiguous }

// ambiguous returns the disk mismatch that err carries.
func ambiguous(err error) (error, bool) {
	var mismatch ambiguousDisk
	if !errors.As(err, &mismatch) {
		return err, false
	}
	return mismatch, true
}

func inspectionNote(err error) string {
	var problem inspectionProblem
	if errors.As(err, &problem) {
		return string(problem)
	}
	var mismatch ambiguousDisk
	if errors.As(err, &mismatch) {
		return string(mismatch)
	}
	return ""
}
func inspectionPath(owner, name string) string {
	return protected.Inventory.Path(owner, name)
}

// The admitted bytes are pinned by hash; selectRoot owns the time window.
func inspectionFor(owner, name string) (rootInspection, error) {
	var proof rootInspection
	a, err := protected.Inventory.Load(inspectionPath(owner, name), owner, &proof)
	if errors.Is(err, protected.ErrMissing) {
		return rootInspection{}, inspectionProblem("missing or unsafe root inspection. Obtain a trusted read-only inspection of the blank root disk")
	}
	if err != nil {
		return rootInspection{}, inspectionProblem("invalid root inspection or wrong context. Verify context, claim, checked, expires and disks")
	}
	proof.hash = a.SHA256
	return proof, nil
}
