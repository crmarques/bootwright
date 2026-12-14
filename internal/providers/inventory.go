package providers

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativefs"
)

var diskUnproved = diagnostics.ErrIsolationRequired

// Trusted inventory is independent of a blueprint and its recovery copy.
type rootInspection struct {
	Claim     string          `json:"claim"`
	Inspected time.Time       `json:"inspected"`
	Expires   time.Time       `json:"expires"`
	Disks     []inspectedDisk `json:"disks"`
}

type inspectedDisk struct {
	Serial string `json:"serialNumber"`
	WWN    string `json:"wwn"`
	Model  string `json:"model"`
	Size   int64  `json:"sizeBytes"`
	Blank  bool   `json:"blank"`
}

func (i rootInspection) selectRoot(now time.Time, claim string, hw *api.MachineHardware) (inspectedDisk, error) {
	if i.Claim != claim || claim == "" || i.Inspected.IsZero() || i.Inspected.After(now) || !now.Before(i.Expires) || i.Expires.Sub(i.Inspected) > 30*time.Minute || len(i.Disks) > 256 {
		return inspectedDisk{}, diskUnproved
	}
	disk, err := i.matchRoot(hw)
	if err != nil || !disk.Blank {
		return inspectedDisk{}, diskUnproved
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
		if v.Size <= 0 || v.Serial == "" || strings.TrimSpace(v.Serial) != v.Serial || strings.ContainsAny(v.Serial+v.WWN, "\n\r\x00") || seen[v.Serial] || v.WWN != "" && seen[v.WWN] {
			return none, diskUnproved
		}
		seen[v.Serial], seen[v.WWN] = true, true
		serials[v.Serial] = true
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

func rootProof(owner, name, claim string, hw *api.MachineHardware) (inspectedDisk, error) {
	proof, err := inspectionFor(owner, name)
	if err != nil {
		return inspectedDisk{}, err
	}
	return proof.selectRoot(time.Now(), claim, hw)
}
func inspectionFor(owner, name string) (rootInspection, error) {
	file := filepath.Join("/etc/bootwright/inventory", owner, name+".json")
	guard := nativefs.Ownership{Owners: nativefs.RootOwner, Sticky: nativefs.StickyRefused}
	st, err := guard.Walk(file)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return rootInspection{}, diskUnproved
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return rootInspection{}, diskUnproved
	}
	var proof rootInspection
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&proof) != nil || dec.Decode(new(any)) != io.EOF {
		return rootInspection{}, diskUnproved
	}
	return proof, nil
}
