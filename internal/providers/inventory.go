package providers

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/diskid"
	"github.com/crmarques/bootwright/internal/nativefs"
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
	DiskProof   string `json:"diskProof,omitempty"`
	LinuxProof  string `json:"linuxProof,omitempty"`
	LinuxIssue  string `json:"linuxIssue,omitempty"`
	VolumeProof string `json:"volumeProof,omitempty"`
	Serial      string `json:"serialNumber"`
	WWN         string `json:"wwn"`
	Model       string `json:"model"`
	Size        int64  `json:"sizeBytes"`
	Blank       bool   `json:"blank"`
}

func (d inspectedDisk) validVolume() bool {
	proof, err := hex.DecodeString(d.VolumeProof)
	return err == nil && len(proof) == sha256.Size && (d.Serial == "" || d.LinuxProof != "" && diskid.ValidSerial(d.Serial)) && diskid.ValidWWN(d.WWN) && diskid.ValidSize(d.Size)
}

func (d inspectedDisk) receiptName() string {
	if d.validVolume() {
		return d.WWN
	}
	return d.Serial
}

func (d inspectedDisk) selector() object {
	s := object{"sizeBytes": d.Size}
	if d.VolumeProof != "" {
		s["volumeProof"] = d.VolumeProof
	} else {
		s["serialNumber"] = d.Serial
	}
	if d.LinuxProof != "" {
		s["serialNumber"] = d.Serial
		if d.LinuxIssue != "" {
			s["linuxIssue"] = d.LinuxIssue
			if d.LinuxIssue == pendingState {
				s["diskProof"] = d.DiskProof
			}
		}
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
		if d.VolumeProof != "" || d.LinuxProof != "" || d.LinuxIssue != "" || d.DiskProof != "" {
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
func inspectionNote(err error) string {
	var problem inspectionProblem
	if errors.As(err, &problem) {
		return string(problem)
	}
	return ""
}
func inspectionPath(owner, name string) string {
	return filepath.Join("/etc/bootwright/inventory", owner, name+".json")
}
func inspectionFor(owner, name string) (rootInspection, error) {
	file := inspectionPath(owner, name)
	guard := nativefs.Ownership{Owners: nativefs.RootOwner, Sticky: nativefs.StickyRefused}
	st, err := guard.Walk(file)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return rootInspection{}, inspectionProblem("missing or unsafe root inspection. Obtain a trusted read-only inspection of the blank root disk")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return rootInspection{}, inspectionProblem("cannot read the root inspection")
	}
	return decodeInspection(data, owner)
}
func decodeInspection(data []byte, owner string) (rootInspection, error) {
	var proof rootInspection
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&proof) != nil || dec.Decode(new(any)) != io.EOF || proof.Context != owner || owner == "" {
		return rootInspection{}, inspectionProblem("invalid root inspection or wrong context. Verify context, claim, checked, expires and disks")
	}
	proof.hash = fmt.Sprintf("%x", sha256.Sum256(data))
	return proof, nil
}
