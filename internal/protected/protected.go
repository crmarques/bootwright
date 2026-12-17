// Package protected admits the protected evidence files and administrator
// inputs under /etc/bootwright (SAFETY-49 to SAFETY-54).
package protected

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
	"time"

	"github.com/crmarques/bootwright/internal/nativefs"
)

const (
	DefaultLifetime = 15 * time.Minute
	maxSize         = 1 << 20
)

var (
	root  = "/etc/bootwright"
	guard = nativefs.Ownership{Owners: nativefs.RootOwner, Sticky: nativefs.StickyRefused}
)

var (
	ErrMissing = errors.New("missing or unsafe")
	ErrInvalid = errors.New("not one JSON object with only the fields of its kind")
	ErrContext = errors.New("written for another context")
	ErrTime    = errors.New("checked or expires is missing, checked is in the future, or the file outlives its lifetime")
	ErrExpired = errors.New("expired")
	ErrSubject = errors.New("written for another subject")
	ErrChanged = errors.New("changed after admission")
)

// Kind is one directory of protected evidence files. Sub is a fixed folder
// below the context id. A Lasting kind has no expires and stays valid until
// it is replaced.
type Kind struct {
	Dir      string
	Sub      string
	Lifetime time.Duration
	Lasting  bool
}

var (
	Inventory          = Kind{Dir: "inventory", Lifetime: 30 * time.Minute}
	Joins              = Kind{Dir: "joins"}
	Reviews            = Kind{Dir: "reviews"}
	Closures           = Kind{Dir: "closures", Lasting: true}
	EngineUpgrades     = Kind{Dir: "engine-upgrades"}
	Fleets             = Kind{Dir: "fleets"}
	Releases           = Kind{Dir: "releases"}
	ClusterRetirements = Kind{Dir: "retirements", Sub: "cluster", Lifetime: 30 * time.Minute}
	AddonRetirements   = Kind{Dir: "retirements", Sub: "addon-run"}
	Replacements       = Kind{Dir: "replacements"}
	Stopped            = Kind{Dir: "stopped"}
	Recoveries         = Kind{Dir: "recoveries"}
	Reconstruction     = Kind{Dir: "reconstruction"}
	Services           = Kind{Dir: "services"}
	Authorities        = Kind{Dir: "authorities"}
	Rotations          = Kind{Dir: "rotations"}
	Repairs            = Kind{Dir: "repairs"}
)

// Kinds lists every kind, for tests that hold each one to the contract.
var Kinds = []Kind{Inventory, Joins, Reviews, Closures, EngineUpgrades, Fleets, Releases, ClusterRetirements, AddonRetirements, Replacements, Stopped, Recoveries, Reconstruction, Services, Authorities, Rotations, Repairs}

func (k Kind) lifetime() time.Duration {
	if k.Lifetime > 0 {
		return k.Lifetime
	}
	return DefaultLifetime
}

func safe(part string) bool {
	return part != "" && part != "." && part != ".." && filepath.Base(part) == part
}

// Path names <dir>/<context>[/<sub>]/<name>.json, or <dir>/<context>.json
// without a name. An unsafe component yields "", which never admits.
func (k Kind) Path(context, name string) string {
	if !safe(context) || name != "" && !safe(name+".json") {
		return ""
	}
	if name == "" {
		return filepath.Join(root, k.Dir, context+".json")
	}
	return filepath.Join(root, k.Dir, context, k.Sub, name+".json")
}

// Admission is an admitted file. SHA256 is the digest of its bytes.
type Admission struct {
	File    string
	SHA256  string
	Checked time.Time
	Expires time.Time
}

type header struct {
	Context *string    `json:"context"`
	Checked *time.Time `json:"checked"`
	Expires *time.Time `json:"expires"`
}

func read(file string) ([]byte, error) {
	if !filepath.IsAbs(file) {
		return nil, ErrMissing
	}
	info, err := guard.Walk(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSize {
		return nil, ErrMissing
	}
	data, err := os.ReadFile(file)
	if err != nil || len(data) > maxSize {
		return nil, ErrMissing
	}
	return data, nil
}

func decode(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	return nil
}

// Admit reads file, decodes it into out and checks the context, the times
// and the subject. out must declare context, checked and expires.
func (k Kind) Admit(file, context string, now time.Time, out any, subject func() bool) (Admission, error) {
	data, err := read(file)
	defer clear(data)
	if err != nil {
		return Admission{}, fmt.Errorf("%s: %w", file, err)
	}
	return k.admit(file, data, context, now, out, subject)
}

func (k Kind) admit(file string, data []byte, context string, now time.Time, out any, subject func() bool) (Admission, error) {
	fail := func(err error) (Admission, error) { return Admission{}, fmt.Errorf("%s: %w", file, err) }
	var h header
	if decode(data, out) != nil || json.Unmarshal(data, &h) != nil {
		return fail(ErrInvalid)
	}
	if h.Context == nil || context == "" || *h.Context != context {
		return fail(ErrContext)
	}
	if h.Checked == nil || h.Checked.IsZero() || now.Before(*h.Checked) || k.Lasting != (h.Expires == nil) {
		return fail(ErrTime)
	}
	a := Admission{File: file, Checked: *h.Checked}
	if !k.Lasting {
		a.Expires = *h.Expires
		if !a.Expires.After(a.Checked) || a.Expires.Sub(a.Checked) > k.lifetime() {
			return fail(ErrTime)
		}
		if !now.Before(a.Expires) {
			return fail(ErrExpired)
		}
	}
	if subject != nil && !subject() {
		return fail(ErrSubject)
	}
	sum := sha256.Sum256(data)
	a.SHA256 = hex.EncodeToString(sum[:])
	return a, nil
}

// Load reads and decodes file and checks its context, leaving the times
// to an owner that rechecks by SHA256 itself.
func (k Kind) Load(file, context string, out any) (Admission, error) {
	data, err := read(file)
	defer clear(data)
	if err != nil {
		return Admission{}, fmt.Errorf("%s: %w", file, err)
	}
	var h header
	if decode(data, out) != nil || json.Unmarshal(data, &h) != nil {
		return Admission{}, fmt.Errorf("%s: %w", file, ErrInvalid)
	}
	if h.Context == nil || context == "" || *h.Context != context {
		return Admission{}, fmt.Errorf("%s: %w", file, ErrContext)
	}
	sum := sha256.Sum256(data)
	return Admission{File: file, SHA256: hex.EncodeToString(sum[:])}, nil
}

// Recheck finds the admitted bytes again. Expiry after admission does not
// stop progress (SAFETY-51).
func (a Admission) Recheck() error {
	if a.SHA256 == "" {
		return fmt.Errorf("%s: %w", a.File, ErrMissing)
	}
	data, err := read(a.File)
	defer clear(data)
	if err != nil {
		return fmt.Errorf("%s: %w", a.File, err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != a.SHA256 {
		return fmt.Errorf("%s: %w", a.File, ErrChanged)
	}
	return nil
}

// Input reads an administrator input of SAFETY-54: the file checks of
// SAFETY-49, with no context, subject or expiry. A missing file reports
// os.ErrNotExist.
func Input(name string, out any) error {
	data, err := InputBytes(name, maxSize)
	if err != nil {
		return err
	}
	if decode(data, out) != nil {
		return fmt.Errorf("%s: %w", filepath.Join(root, name), ErrInvalid)
	}
	return nil
}

// InputBytes reads an administrator input of SAFETY-54 that is not JSON,
// at most limit bytes, under the same file checks. A missing file reports
// os.ErrNotExist.
func InputBytes(name string, limit int64) ([]byte, error) {
	file := filepath.Join(root, name)
	if !filepath.IsLocal(name) {
		return nil, fmt.Errorf("%s: %w", file, ErrMissing)
	}
	if _, err := os.Lstat(file); errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	data, err := read(file)
	if err != nil || int64(len(data)) > limit {
		clear(data)
		return nil, fmt.Errorf("%s: %w", file, ErrMissing)
	}
	return data, nil
}

// Sandbox moves the root into a fresh directory owned by the test account
// until the test ends. Only tests call it.
func Sandbox(t interface {
	TempDir() string
	Cleanup(func())
}) string {
	dir := t.TempDir()
	oldRoot, oldGuard, oldOwner := root, guard, owner
	root, guard = dir, nativefs.Ownership{Top: dir, Owners: nativefs.AccountOwner(uint32(os.Geteuid())), Sticky: nativefs.StickyRefused}
	owner = [2]int{os.Geteuid(), os.Getegid()}
	t.Cleanup(func() { root, guard, owner = oldRoot, oldGuard, oldOwner })
	return dir
}
