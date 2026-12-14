package workspace

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// MachineClaim identifies a physical system, never ownership of the hardware.
// The controller retains these facts independently of any recovery backup.
type MachineClaim struct {
	Context   string   `json:"context"`
	Machine   string   `json:"machine"`
	Endpoint  string   `json:"endpoint"`
	UUID      string   `json:"uuid"`
	Serial    string   `json:"serial"`
	Addresses []string `json:"addresses"`
}

func (c MachineClaim) Identity() string {
	raw, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (s Store) CheckClaim(c MachineClaim) (bool, error) { return s.claim(c, "check") }
func (s Store) TakeClaim(c MachineClaim) error          { _, err := s.claim(c, "take"); return err }
func (s Store) ReleaseClaim(c MachineClaim) error       { _, err := s.claim(c, "release"); return err }

func (s Store) ReleaseRecorded(owner, machine, digest string) error {
	_, err := s.changeClaim(MachineClaim{Context: owner, Machine: machine}, "release", digest)
	return err
}

func (s Store) claim(c MachineClaim, action string) (bool, error) {
	return s.changeClaim(c, action, c.Identity())
}

// Lock the stable directory inode across the check and atomic replacement.
// Preview performs no writes, including on a controller without a ledger yet.
func (s Store) changeClaim(c MachineClaim, action, digest string) (bool, error) {
	root, err := os.Open(s.Root)
	if err != nil {
		return false, err
	}
	defer root.Close()
	mode := syscall.LOCK_EX
	if action == "check" {
		mode = syscall.LOCK_SH
	}
	if err = syscall.Flock(int(root.Fd()), mode); err != nil {
		return false, err
	}
	path := filepath.Join(s.Root, "claims.json")
	data, err := os.ReadFile(path)
	claims := []MachineClaim{}
	if err == nil {
		if json.Unmarshal(data, &claims) != nil || claims == nil {
			return false, errors.New("unreadable physical claims")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	found := -1
	for i, prior := range claims {
		if prior.Endpoint == "" || prior.UUID == "" || prior.Context == "" || prior.Machine == "" {
			return false, errors.New("invalid physical claim")
		}
		if prior.Context == c.Context && prior.Machine == c.Machine {
			if prior.Identity() != digest || found >= 0 {
				return false, diagnostics.ErrIdentityMismatch
			}
			found = i
		} else if prior.Endpoint == c.Endpoint || prior.UUID == c.UUID || slices.ContainsFunc(prior.Addresses, func(addr string) bool { return slices.Contains(c.Addresses, addr) }) {
			return false, diagnostics.ErrClaimedElsewhere
		}
	}
	switch {
	case action == "take" && found < 0:
		claims = append(claims, c)
	case action == "release" && found >= 0:
		claims = slices.Delete(claims, found, found+1)
	default:
		return found >= 0, nil
	}
	data, err = json.Marshal(claims)
	if err != nil {
		return false, err
	}
	return found >= 0, writeFile(path, data)
}
