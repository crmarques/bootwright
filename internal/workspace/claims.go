package workspace

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativefs"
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
func (s Store) TakeClaim(c MachineClaim) error {
	if !c.complete() {
		return diagnostics.ErrIdentityMismatch
	}
	_, err := s.claim(c, "take")
	return err
}
func (s Store) ReleaseClaim(c MachineClaim) error { _, err := s.claim(c, "release"); return err }

func (s Store) ReleaseRecorded(owner, machine, digest string) error {
	_, err := s.changeClaim(MachineClaim{Context: owner, Machine: machine}, "release", digest)
	return err
}

func (s Store) claim(c MachineClaim, action string) (bool, error) {
	return s.changeClaim(c, action, c.Identity())
}

// A reservation protects the controller endpoint and hardware before the
// first install. It is never evidence of a completed provisioning step.
type claimEntry struct {
	MachineClaim
	Reserved bool `json:"reserved,omitempty"`
}

func (s Store) ReserveHardware(batch []MachineClaim) error {
	if len(batch) == 0 {
		return nil
	}
	return s.updateClaims(false, func(claims *[]claimEntry) (bool, error) {
		changed := false
		for _, c := range batch {
			if c.Context == "" || c.Machine == "" || c.UUID == "" || c.Endpoint == "" || c.Context != batch[0].Context {
				return false, diagnostics.ErrIdentityMismatch
			}
			i, err := findClaim(*claims, c, c.Identity())
			if err != nil {
				return false, fmt.Errorf("%w: %s", err, c.Machine)
			}
			if i < 0 {
				*claims = append(*claims, claimEntry{MachineClaim: c, Reserved: true})
				changed = true
			}
		}
		return changed, nil
	})
}

func (s Store) RequireReservation(c MachineClaim) error {
	return s.updateClaims(true, func(claims *[]claimEntry) (bool, error) {
		i, err := findClaim(*claims, c, c.Identity())
		if err != nil {
			return false, err
		}
		if i < 0 || !(*claims)[i].Reserved {
			return false, diagnostics.ErrIdentityMismatch
		}
		return false, nil
	})
}

// A direct hardware action only reserves a Machine. Installation promotes
// the entry to a claim, which must survive until retirement.
func contextClaims(claims []claimEntry, owner string) (map[string]string, []string, error) {
	reserved := make(map[string]string)
	var held []string
	for _, c := range claims {
		if !c.complete() {
			return nil, nil, errors.New("destroy.in-use: incomplete hardware claim")
		}
		if c.Context != owner {
			continue
		}
		if !c.Reserved {
			held = append(held, c.Machine)
			continue
		}
		if _, exists := reserved[c.Machine]; exists {
			return nil, nil, errors.New("destroy.in-use: duplicate hardware reservation")
		}
		reserved[c.Machine] = c.Identity()
	}
	return reserved, held, nil
}

// InspectClaims separates temporary reservations from installed machines
// using one locked snapshot. Only installation claims block deletion.
func (s Store) InspectClaims(owner string) (reserved map[string]string, held []string, err error) {
	reserved, held, err = s.inspectClaims(owner)
	if errors.Is(err, unreadableClaims) {
		err = errors.New("destroy.in-use: unreadable claims")
	}
	return
}

func (s Store) inspectClaims(owner string) (reserved map[string]string, held []string, err error) {
	err = s.updateClaims(true, func(claims *[]claimEntry) (bool, error) {
		var e error
		reserved, held, e = contextClaims(*claims, owner)
		return false, e
	})
	slices.Sort(held)
	return
}

func (s Store) releaseReservations(owner string, reviewed map[string]string) error {
	return s.updateClaims(false, func(claims *[]claimEntry) (bool, error) {
		reserved, held, err := contextClaims(*claims, owner)
		if err != nil {
			return false, err
		}
		if len(held) != 0 || !maps.Equal(reserved, reviewed) {
			return false, errors.New("safety.acceptance-required: hardware claims changed")
		}
		*claims = slices.DeleteFunc(*claims, func(c claimEntry) bool { return c.Context == owner && c.Reserved })
		return len(reserved) > 0, nil
	})
}

// A claim over SSH has no BMC endpoint. It names the server by the
// permanent MACs and, when the firmware sets one, the UUID its host reports.
func (c MachineClaim) complete() bool {
	if c.Context == "" || c.Machine == "" {
		return false
	}
	if c.Endpoint != "" {
		return c.UUID != ""
	}
	return c.UUID != "" || len(c.Addresses) > 0
}

func (c MachineClaim) overlaps(other MachineClaim) bool {
	return c.Endpoint != "" && c.Endpoint == other.Endpoint || c.UUID != "" && c.UUID == other.UUID ||
		slices.ContainsFunc(c.Addresses, func(addr string) bool { return slices.Contains(other.Addresses, addr) })
}

func findClaim(claims []claimEntry, c MachineClaim, digest string) (int, error) {
	found := -1
	for i, prior := range claims {
		if !prior.complete() {
			return -1, errors.New("invalid physical claim")
		}
		if prior.Context == c.Context && prior.Machine == c.Machine {
			if prior.Identity() != digest || found >= 0 {
				return -1, diagnostics.ErrIdentityMismatch
			}
			found = i
		} else if prior.overlaps(c) {
			return -1, diagnostics.ErrClaimedElsewhere
		}
	}
	return found, nil
}

func (s Store) changeClaim(c MachineClaim, action, digest string) (bool, error) {
	var held bool
	err := s.updateClaims(action == "check", func(claims *[]claimEntry) (bool, error) {
		found, err := findClaim(*claims, c, digest)
		if err != nil {
			return false, err
		}
		held = found >= 0 && !(*claims)[found].Reserved
		switch {
		case action == "take" && found < 0:
			*claims = append(*claims, claimEntry{MachineClaim: c})
		case action == "take" && !held:
			(*claims)[found].Reserved = false
		case action == "release" && held:
			*claims = slices.Delete(*claims, found, found+1)
		default:
			return false, nil
		}
		return true, nil
	})
	return held, err
}

var unreadableClaims = errors.New("state.store-format: the hardware claim ledger claims.json cannot be read by this build; it is left unchanged")

// CheckClaims validates the shared ledger without disclosing any entries.
func (s Store) CheckClaims() (present bool, err error) {
	err = s.updateClaims(true, func(claims *[]claimEntry) (bool, error) {
		present = len(*claims) > 0
		_, _, e := contextClaims(*claims, "")
		return false, e
	})
	return
}

// Lock the stable directory inode across validation and atomic replacement.
func (s Store) updateClaims(readOnly bool, update func(*[]claimEntry) (bool, error)) error {
	root, err := nativefs.OpenNoFollow(s.Root, syscall.O_RDONLY|syscall.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer root.Close()
	mode := syscall.LOCK_EX
	if readOnly {
		mode = syscall.LOCK_SH
	}
	// A claim transaction only reads or atomically replaces a small file.
	// A stalled holder must not strand a machine command indefinitely.
	deadline := time.Now().Add(2 * time.Second)
	for {
		err = syscall.Flock(int(root.Fd()), mode|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			break
		}
		if !time.Now().Before(deadline) {
			return errors.New("safety.object-busy: hardware claims are locked, wait for other operations to finish and retry")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	path := filepath.Join(s.Root, "claims.json")
	claims := []claimEntry{}
	data, err := nativefs.ReadPrivateAt(root, "claims.json")
	if err == nil {
		if json.Unmarshal(data, &claims) != nil || claims == nil {
			return unreadableClaims
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return unreadableClaims
	}
	changed, err := update(&claims)
	if err != nil || !changed {
		return err
	}
	data, err = json.Marshal(claims)
	if err != nil {
		return err
	}
	return writeFile(path, data)
}
