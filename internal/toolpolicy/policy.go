// Package toolpolicy owns /etc/bootwright/tools.json and the signer keys it
// names: the strict reader, the canonical writer, the families and their
// fixed vendor locations, key inspection and signature checks
// (CONTROLLER-34, CONTROLLER-39, CONTROLLER-47 to CONTROLLER-50, TRUST-47
// to TRUST-49).
package toolpolicy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/protected"
)

const (
	// Root is where the administrator inputs live on every controller.
	Root = "/etc/bootwright"
	// File is tools.json below Root.
	File = "tools.json"
	// SignerDir holds the signer key files below Root.
	SignerDir = "trust/signers"
	// MaxKeySize bounds a key file (CONTROLLER-34, CONTROLLER-49).
	MaxKeySize = 64 << 10
	// MaxLayoutSize bounds each fetched checksum list or signature
	// (CONTROLLER-47).
	MaxLayoutSize = 1 << 20
)

type Client struct {
	Version       string `json:"version"`
	SHA256        string `json:"sha256"`
	ServerVersion string `json:"serverVersion,omitempty"`
}

// SignedList is one signed OpenPGP message whose content is the checksum
// list, such as Red Hat's sha256sum.txt.gpg.
type SignedList struct {
	File string `json:"file"`
}

// ChecksumList is a checksum list with a detached signature.
type ChecksumList struct {
	File      string `json:"file"`
	Signature string `json:"signature"`
}

// PerFile is a detached signature per download at the download's URL with
// Suffix appended.
type PerFile struct {
	Suffix string `json:"suffix"`
}

type Signer struct {
	KeyFile      string        `json:"keyFile"`
	Fingerprint  string        `json:"fingerprint"`
	Tools        []string      `json:"tools"`
	Origins      []string      `json:"origins"`
	SignedList   *SignedList   `json:"signedList,omitempty"`
	ChecksumList *ChecksumList `json:"checksumList,omitempty"`
	PerFile      *PerFile      `json:"perFile,omitempty"`
}

// Layout names the signer's layout as provenance records it.
func (s Signer) Layout() string {
	switch {
	case s.SignedList != nil:
		return LayoutSignedList
	case s.ChecksumList != nil:
		return LayoutChecksumList
	}
	return LayoutPerFile
}

// Policy is the decoded tools.json. The zero value is an absent file: no
// approval, no signer and no revocation.
type Policy struct {
	Signers        map[string]Signer `json:"signers,omitempty"`
	RunningClients map[string]Client `json:"runningClients,omitempty"`
	Virtualization map[string]Client `json:"virtualization,omitempty"`
	Downloads      map[string]string `json:"downloads,omitempty"`
	ReleaseImages  map[string]string `json:"releaseImages,omitempty"`
	Revoked        []string          `json:"revoked,omitempty"`

	digest string
	keys   map[string][]byte
	broken map[string]string
}

var (
	patchVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	signerName   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	fingerprint  = regexp.MustCompile(`^(?:[0-9A-F]{40}|[0-9A-F]{64})$`)
	layoutName   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	hexDigest    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	hostName     = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)
)

// ValidHost reports a lower-case DNS host name without port, the grammar of
// an entry of signers.<name>.origins.
func ValidHost(host string) bool { return len(host) <= 253 && hostName.MatchString(host) }

// ValidDigest reports a SHA-256 of 64 lower-case hex digits.
func ValidDigest(hash string) bool { return hexDigest.MatchString(hash) }

// KeyFile is the only path a signer's key may have.
func KeyFile(name string) string { return Root + "/" + SignerDir + "/" + name + ".asc" }

// ValidSignerName reports the grammar of a signer name.
func ValidSignerName(name string) bool { return signerName.MatchString(name) }

// Digest is the SHA-256 of the file the policy was read from, or "" for an
// absent file. A writer compares it before it replaces the file.
func (p Policy) Digest() string { return p.digest }

// Key returns the bytes of a signer's key file as Read or Check found them.
func (p Policy) Key(name string) []byte { return p.keys[name] }

// IsRevoked reports a digest that revoked holds.
func (p Policy) IsRevoked(hash string) bool { return hash != "" && slices.Contains(p.Revoked, hash) }

// SignerFor returns the one signer whose scope covers family on host.
// Decode refuses overlapping scopes, so at most one exists.
func (p Policy) SignerFor(family, host string) (string, Signer, bool) {
	for _, name := range slices.Sorted(maps.Keys(p.Signers)) {
		s := p.Signers[name]
		if slices.Contains(s.Tools, family) && slices.Contains(s.Origins, host) {
			return name, s, true
		}
	}
	return "", Signer{}, false
}

// SignerByFingerprint returns the signer that declares fingerprint.
func (p Policy) SignerByFingerprint(fpr string) (string, Signer, bool) {
	for name, s := range p.Signers {
		if s.Fingerprint == fpr {
			return name, s, true
		}
	}
	return "", Signer{}, false
}

var unsafePolicy = diagnostics.ErrContentUnavailable.Detail("check /etc/bootwright/tools.json and its permissions")

// Read reads tools.json and every key file it names under the file checks of
// SAFETY-54. An absent tools.json is the zero policy. An unsafe or invalid
// tools.json refuses the whole policy; an unusable key file only marks its
// signer (KeyProblem) (CONTROLLER-34).
func Read() (Policy, error) {
	p, data, err := Current()
	clear(data)
	return p, err
}

// Current reads as Read does and also returns the bytes of tools.json, nil
// for an absent file, from which a writer shows its diff (CONTROLLER-48).
func Current() (Policy, []byte, error) {
	data, err := protected.InputBytes(File, 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return Policy{}, nil, nil
	}
	if err != nil {
		return Policy{}, nil, unsafePolicy
	}
	p, err := Check(data)
	if err != nil {
		clear(data)
		return Policy{}, nil, err
	}
	return p, data, nil
}

// Check holds data to the reader of CONTROLLER-34, including the file
// checks of each key file it names, as a writer must before it replaces
// tools.json. A key file that fails them is reported by KeyProblem, not as
// an error.
func Check(data []byte) (Policy, error) {
	p, err := Decode(data)
	if err != nil {
		return Policy{}, err
	}
	p.keys, p.broken = map[string][]byte{}, map[string]string{}
	for name := range p.Signers {
		key, err := protected.InputBytes(SignerDir+"/"+name+".asc", MaxKeySize)
		switch {
		case errors.Is(err, os.ErrNotExist):
			p.broken[name] = "its key file " + KeyFile(name) + " is missing"
		case err != nil:
			p.broken[name] = "its key file " + KeyFile(name) + " is unsafe or larger than 64 KiB"
		case !armoredPublicKey(key):
			clear(key)
			p.broken[name] = "its key file " + KeyFile(name) + " is not one ASCII-armored public key block"
		default:
			p.keys[name] = key
		}
	}
	return p, nil
}

// KeyProblem says why a declared signer's key file cannot be used, or ""
// when Read or Check found it sound. Such a signer approves nothing, and
// nothing else in the policy is affected (CONTROLLER-34).
func (p Policy) KeyProblem(name string) string { return p.broken[name] }

// Decode reads tools.json strictly: one JSON object, no unknown or repeated
// member, and every field of CONTROLLER-34 valid. It reads no key file.
func Decode(data []byte) (Policy, error) {
	var p Policy
	if len(data) > 1<<20 || uniqueMembers(data) != nil {
		return Policy{}, invalid("not one JSON object without repeated members")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF {
		return Policy{}, invalid("not one JSON object with only the fields of tools.json")
	}
	if err := p.validate(); err != nil {
		return Policy{}, err
	}
	sum := sha256.Sum256(data)
	p.digest = hex.EncodeToString(sum[:])
	return p, nil
}

// Encode writes the canonical form of p: two-space indented JSON with
// sorted members and one final line feed. It refuses a policy that Decode
// would refuse, so a writer never produces a file the reader rejects.
func Encode(p Policy) ([]byte, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, invalid("cannot encode")
	}
	return append(data, '\n'), nil
}

const invalidPrefix = "/etc/bootwright/tools.json is invalid: "

func invalid(reason string) error {
	return diagnostics.ErrContentUnavailable.Detail(invalidPrefix + reason)
}

// Validate returns the field of CONTROLLER-34 that p breaks, as a plain
// reason for a command that is about to write it.
func (p Policy) Validate() error {
	if err := p.validate(); err != nil {
		_, reason, _ := strings.Cut(err.Error(), invalidPrefix)
		return errors.New(reason)
	}
	return nil
}

func (p Policy) validate() error {
	for name, hash := range p.Downloads {
		family, _, ok := SplitArtifact(name)
		if !ok || !Signable(family) || !ValidDigest(hash) {
			return invalid("downloads." + name)
		}
	}
	for version, hash := range p.ReleaseImages {
		if !patchVersion.MatchString(version) || !ValidDigest(hash) {
			return invalid("releaseImages." + version)
		}
	}
	for release, c := range p.RunningClients {
		if !patchVersion.MatchString(release) || !patchVersion.MatchString(c.Version) || minor(release) != minor(c.Version) || !ValidDigest(c.SHA256) || c.ServerVersion != "" {
			return invalid("runningClients." + release)
		}
	}
	for provider, c := range p.Virtualization {
		if provider == "" || !patchVersion.MatchString(c.Version) || !ValidDigest(c.SHA256) || c.ServerVersion == "" {
			return invalid("virtualization." + provider)
		}
	}
	seen := map[string]bool{}
	for _, hash := range p.Revoked {
		if !ValidDigest(hash) || seen[hash] {
			return invalid("revoked")
		}
		seen[hash] = true
	}
	fingerprints := map[string]bool{}
	scopes := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(p.Signers)) {
		s := p.Signers[name]
		if err := s.validate(name); err != nil {
			return err
		}
		if fingerprints[s.Fingerprint] {
			return invalid("signers." + name + ".fingerprint repeats another signer's")
		}
		fingerprints[s.Fingerprint] = true
		for _, family := range s.Tools {
			for _, host := range s.Origins {
				scope := family + " " + host
				if other, taken := scopes[scope]; taken {
					return invalid("signers." + name + " and signers." + other + " both cover " + family + " on " + host)
				}
				scopes[scope] = name
			}
		}
	}
	return nil
}

func (s Signer) validate(name string) error {
	field := func(f string) error { return invalid("signers." + name + f) }
	if !ValidSignerName(name) {
		return field("")
	}
	if s.KeyFile != KeyFile(name) {
		return field(".keyFile")
	}
	if !fingerprint.MatchString(s.Fingerprint) {
		return field(".fingerprint")
	}
	if len(s.Tools) == 0 || len(s.Origins) == 0 {
		return field(".tools and .origins")
	}
	for i, family := range s.Tools {
		if !Signable(family) || slices.Contains(s.Tools[:i], family) {
			return field(".tools")
		}
	}
	for i, host := range s.Origins {
		if !ValidHost(host) || slices.Contains(s.Origins[:i], host) {
			return field(".origins")
		}
	}
	for _, family := range s.Tools {
		if !slices.Contains(s.Origins, Origin(family)) {
			return field(".origins lacks " + Origin(family) + ", the fixed host of " + family)
		}
	}
	layouts := 0
	for _, set := range []bool{s.SignedList != nil, s.ChecksumList != nil, s.PerFile != nil} {
		if set {
			layouts++
		}
	}
	switch {
	case layouts != 1:
		return field(" needs exactly one of signedList, checksumList and perFile")
	case s.SignedList != nil && !layoutSegment(s.SignedList.File):
		return field(".signedList.file")
	case s.ChecksumList != nil && (!layoutSegment(s.ChecksumList.File) || !layoutSegment(s.ChecksumList.Signature) || s.ChecksumList.File == s.ChecksumList.Signature):
		return field(".checksumList")
	case s.PerFile != nil && (!strings.HasPrefix(s.PerFile.Suffix, ".") || !layoutSegment(s.PerFile.Suffix)):
		return field(".perFile.suffix")
	}
	return nil
}

func layoutSegment(name string) bool {
	return layoutName.MatchString(name) && name != "." && name != ".."
}

func minor(version string) string { return version[:strings.LastIndexByte(version, '.')] }

// uniqueMembers refuses a repeated member in any object, which
// encoding/json would otherwise resolve silently to the last one.
func uniqueMembers(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	var walk func() error
	walk = func() error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch tok {
		case json.Delim('{'):
			seen := map[string]bool{}
			for dec.More() {
				key, err := dec.Token()
				if err != nil {
					return err
				}
				name, _ := key.(string)
				if seen[name] {
					return fmt.Errorf("repeated member %q", name)
				}
				seen[name] = true
				if err = walk(); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		case json.Delim('['):
			for dec.More() {
				if err = walk(); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		}
		return nil
	}
	return walk()
}

// Host returns the host of a fetched URL, the origin a signer must cover.
func Host(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
