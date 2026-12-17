package toolpolicy

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativeexec"
)

// Paths of the host's gnupg2 (CONTROLLER-47). Tests in this package may
// point them elsewhere.
var (
	gpgPath  = "/usr/bin/gpg"
	gpgvPath = "/usr/bin/gpgv"
	now      = time.Now
)

// Key is what gpg reports about the one primary key of a key file.
type Key struct {
	Fingerprint string    `json:"fingerprint"`
	UserIDs     []string  `json:"userIds,omitempty"`
	Created     time.Time `json:"created"`
	Expires     time.Time `json:"expires,omitzero"`
	Algorithm   string    `json:"algorithm"`
}

type inspected struct {
	Key
	expired, revoked bool
	binary           []byte
}

var missingGnuPG = diagnostics.ErrContentUnavailable.Detail("/usr/bin/gpg or /usr/bin/gpgv of gnupg2 is missing or unsafe; run bootwright controller install")

// Inspect reads one ASCII-armored public key with gpg --show-keys in an empty
// private home directory and refuses what CONTROLLER-49 refuses: no key, more
// than one primary key, secret key material, an expired or revoked key, a key
// that cannot sign (trust.signer-key-refused), and an algorithm the host's
// gnupg2 cannot verify (trust.signer-key-unsupported).
func Inspect(ctx context.Context, armored []byte) (Key, error) {
	k, err := inspect(ctx, armored)
	if err != nil {
		return Key{}, err
	}
	switch {
	case k.revoked:
		return Key{}, diagnostics.ErrSignerKeyRefused.Detail("the key is revoked")
	case k.expired:
		return Key{}, diagnostics.ErrSignerKeyRefused.Detail("the key expired on " + k.Expires.UTC().Format(time.DateOnly))
	}
	return k.Key, nil
}

// The states of a declared key that controller trust show reports.
const (
	KeyUsable    = "usable"
	KeyExpired   = "expired"
	KeyRevoked   = "revoked"
	KeyMismatch  = "fingerprint-mismatch"
	KeyUnusable  = "unusable"
	KeyUnchecked = "unchecked"
)

// Status reads a declared key for display without refusing it: what gpg
// reports and whether it can still approve a download with fingerprint fpr.
func Status(ctx context.Context, armored []byte, fpr string) (Key, string) {
	k, err := inspect(ctx, armored)
	switch {
	case err == missingGnuPG || ctx.Err() != nil:
		return Key{}, KeyUnchecked
	case err != nil:
		return Key{}, KeyUnusable
	case k.Fingerprint != fpr:
		return Key{}, KeyMismatch
	case k.revoked:
		return k.Key, KeyRevoked
	case k.expired:
		return k.Key, KeyExpired
	}
	return k.Key, KeyUsable
}

// MatchFingerprint compares a typed fingerprint with the key's: the full
// 40 or 64 hex digits once spaces are removed, without case. A key id is
// never enough.
func MatchFingerprint(typed string, k Key) (string, error) {
	fpr, ok := NormalizeFingerprint(typed)
	if !ok {
		return "", diagnostics.ErrFingerprintMismatch.Detail("give the full fingerprint of 40 or 64 hex digits that the vendor publishes, not a key id")
	}
	if fpr != k.Fingerprint {
		// Never print the key's own fingerprint: the operator must not copy it
		// from the key it is checking (CONTROLLER-49).
		return "", diagnostics.ErrFingerprintMismatch.Detail("the key's primary fingerprint differs from " + fpr + "; compare the key with the fingerprint the vendor publishes")
	}
	return fpr, nil
}

// NormalizeFingerprint removes spaces and upper-cases a full fingerprint.
func NormalizeFingerprint(typed string) (string, bool) {
	fpr := strings.ToUpper(strings.ReplaceAll(typed, " ", ""))
	return fpr, fingerprint.MatchString(fpr)
}

func refused(reason string) error { return diagnostics.ErrSignerKeyRefused.Detail(reason) }

func unsupported() error {
	return diagnostics.ErrSignerKeyUnsupported.Detail("the controller's gnupg2 cannot verify the key's algorithm")
}

// inspect reports the key without judging expiry or revocation, so that a
// recheck can tell an expired key from a broken one (TRUST-49).
func inspect(ctx context.Context, armored []byte) (inspected, error) {
	binary, ok := dearmor(armored)
	if !ok {
		if bytes.Contains(armored, []byte("PRIVATE KEY BLOCK")) {
			return inspected{}, refused("the file holds secret key material")
		}
		return inspected{}, refused("the file is not one ASCII-armored OpenPGP public key block")
	}
	if tag, _ := firstPacket(binary); tag == 5 || tag == 7 {
		return inspected{}, refused("the file holds secret key material")
	}
	gpg, err := nativeexec.Qualify(gpgPath)
	if err != nil {
		return inspected{}, missingGnuPG
	}
	dir, err := os.MkdirTemp("", "bootwright-gpg-")
	if err != nil {
		return inspected{}, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "key.gpg")
	if err = os.WriteFile(file, binary, 0600); err != nil {
		return inspected{}, err
	}
	out := nativeexec.Refusing(1 << 20)
	result := nativeexec.Run(ctx, nativeexec.Command{
		Path: gpg, Env: gnupgEnv(dir), Dir: dir, Stdout: out,
		Args: []string{"--homedir", dir, "--batch", "--no-options", "--no-autostart", "--no-tty", "--with-colons", "--fixed-list-mode", "--show-keys", file},
	})
	if ctx.Err() != nil {
		return inspected{}, ctx.Err()
	}
	failed := out.Overflowed() || result.Outcome != nativeexec.Exited
	k, err := parseColons(out.Bytes(), failed)
	if err == errNoKey {
		if algo, ok := packetAlgorithm(binary); ok && !supported(ctx, algo) {
			return inspected{}, unsupported()
		}
		return inspected{}, refused("the file holds no public key that gpg can read")
	}
	if err != nil {
		return inspected{}, err
	}
	if !supported(ctx, k.algo) {
		return inspected{}, unsupported()
	}
	if !k.expired && !k.revoked && !strings.Contains(k.caps, "S") {
		return inspected{}, refused("neither the primary key nor a subkey can sign")
	}
	k.binary = binary
	return k.inspected, nil
}

func gnupgEnv(dir string) []string {
	return []string{"HOME=" + dir, "GNUPGHOME=" + dir, "LC_ALL=C", "PATH=/nonexistent"}
}

type colonKey struct {
	inspected
	algo int
	caps string
}

type keyError string

func (e keyError) Error() string { return string(e) }

const errNoKey keyError = "no key"

func parseColons(out []byte, failed bool) (colonKey, error) {
	var k colonKey
	primaries, primaryFpr := 0, false
	for line := range strings.SplitSeq(string(out), "\n") {
		f := strings.Split(line, ":")
		switch f[0] {
		case "sec", "ssb":
			return k, refused("the file holds secret key material")
		case "pub":
			primaries++
			if len(f) < 12 {
				return k, refused("gpg did not describe the key")
			}
			k.revoked = f[1] == "r"
			k.expired = f[1] == "e"
			k.algo, _ = strconv.Atoi(f[3])
			k.Algorithm = algorithms[k.algo]
			k.Created = unixField(f[5])
			k.Expires = unixField(f[6])
			k.caps = f[11]
			primaryFpr = true
		case "sub":
			primaryFpr = false
		case "fpr":
			if primaryFpr && len(f) > 9 {
				k.Fingerprint = f[9]
				primaryFpr = false
			}
		case "uid":
			if len(f) > 9 && primaries == 1 {
				k.UserIDs = append(k.UserIDs, f[9])
			}
		}
	}
	switch {
	case primaries > 1:
		return k, refused("the file holds more than one primary key")
	case primaries == 0 || failed:
		return k, errNoKey
	case !fingerprint.MatchString(k.Fingerprint) || k.Created.IsZero():
		return k, refused("gpg did not describe the key")
	}
	if !k.Expires.IsZero() && !now().Before(k.Expires) {
		k.expired = true
	}
	return k, nil
}

func unixField(s string) time.Time {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}

// OpenPGP public key algorithm ids and the names gpg --version lists.
var algorithms = map[int]string{1: "RSA", 2: "RSA", 3: "RSA", 16: "ELG", 17: "DSA", 18: "ECDH", 19: "ECDSA", 20: "ELG", 22: "EDDSA"}

var pubkeyLine = regexp.MustCompile(`(?m)^Pubkey: (.*(?:\n[ \t]+.*)*)`)

// supported asks the host's gpg which public key algorithms it verifies,
// so a newer gnupg2 that adds an algorithm needs no Bootwright change.
func supported(ctx context.Context, algo int) bool {
	name, known := algorithms[algo]
	if !known {
		return false
	}
	gpg, err := nativeexec.Qualify(gpgPath)
	if err != nil {
		return false
	}
	dir, err := os.MkdirTemp("", "bootwright-gpg-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	out := nativeexec.Refusing(64 << 10)
	result := nativeexec.Run(ctx, nativeexec.Command{Path: gpg, Env: gnupgEnv(dir), Dir: dir, Stdout: out, Args: []string{"--homedir", dir, "--no-options", "--version"}})
	m := pubkeyLine.FindStringSubmatch(out.String())
	if !result.Succeeded() || m == nil {
		return false
	}
	return slices.ContainsFunc(strings.FieldsFunc(m[1], func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }), func(s string) bool { return s == name })
}

const (
	beginPublic = "-----BEGIN PGP PUBLIC KEY BLOCK-----"
	endPublic   = "-----END PGP PUBLIC KEY BLOCK-----"
)

var armorHeader = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*: .*$`)

func armoredPublicKey(data []byte) bool {
	_, ok := dearmor(data)
	return ok
}

// KeyBlock takes the one ASCII-armored public key block out of a key file
// that a vendor publishes with text before or after it, and returns that key
// re-encoded as a bare block without armor headers, so the stored key file
// holds nothing that only the fingerprint check could vouch for
// (CONTROLLER-49).
func KeyBlock(data []byte) ([]byte, error) {
	if len(data) > MaxKeySize {
		return nil, refused("the key is larger than 64 KiB")
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	begin, end := -1, -1
	for i, line := range lines {
		line = strings.TrimRight(line, " \t")
		lines[i] = line
		switch {
		case line == beginPublic && begin < 0:
			begin = i
		case line == endPublic && begin >= 0 && end < 0:
			end = i
		case strings.Contains(line, "PRIVATE KEY BLOCK"):
			return nil, refused("the file holds secret key material")
		case strings.Contains(line, "-----BEGIN") || strings.Contains(line, "-----END"):
			return nil, refused("the file holds an armor line other than those of one public key block")
		}
	}
	if begin < 0 || end < 0 {
		return nil, refused("the file is not one ASCII-armored OpenPGP public key block")
	}
	binary, ok := dearmor([]byte(strings.Join(lines[begin:end+1], "\n")))
	if !ok {
		return nil, refused("the file is not one ASCII-armored OpenPGP public key block")
	}
	block := armor(binary)
	if len(block) > MaxKeySize {
		return nil, refused("the key is larger than 64 KiB")
	}
	return block, nil
}

func armor(binary []byte) []byte {
	text := base64.StdEncoding.EncodeToString(binary)
	var b strings.Builder
	b.WriteString(beginPublic + "\n\n")
	for len(text) > 64 {
		b.WriteString(text[:64] + "\n")
		text = text[64:]
	}
	c := crc24(binary)
	b.WriteString(text + "\n=" + base64.StdEncoding.EncodeToString([]byte{byte(c >> 16), byte(c >> 8), byte(c)}) + "\n" + endPublic + "\n")
	return []byte(b.String())
}

// dearmor accepts exactly one ASCII-armored public key block with only
// white space around it, and checks its CRC-24 when present.
func dearmor(data []byte) ([]byte, bool) {
	if len(data) > MaxKeySize {
		return nil, false
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n")), "\n")
	if len(lines) < 3 || lines[0] != beginPublic || lines[len(lines)-1] != endPublic {
		return nil, false
	}
	body := lines[1 : len(lines)-1]
	for len(body) > 0 && armorHeader.MatchString(body[0]) {
		body = body[1:]
	}
	if len(body) > 0 && body[0] == "" {
		body = body[1:]
	}
	var crc string
	if n := len(body); n > 0 && strings.HasPrefix(body[n-1], "=") {
		crc, body = body[n-1][1:], body[:n-1]
	}
	var b64 strings.Builder
	for _, line := range body {
		if line == "" || strings.ContainsAny(line, "-:") {
			return nil, false
		}
		b64.WriteString(line)
	}
	binary, err := base64.StdEncoding.Strict().DecodeString(b64.String())
	if err != nil || len(binary) == 0 {
		return nil, false
	}
	if crc != "" {
		sum, err := base64.StdEncoding.Strict().DecodeString(crc)
		if err != nil || len(sum) != 3 || uint32(sum[0])<<16|uint32(sum[1])<<8|uint32(sum[2]) != crc24(binary) {
			return nil, false
		}
	}
	return binary, true
}

func crc24(data []byte) uint32 {
	crc := uint32(0xB704CE)
	for _, b := range data {
		crc ^= uint32(b) << 16
		for range 8 {
			crc <<= 1
			if crc&0x1000000 != 0 {
				crc ^= 0x1864CFB
			}
		}
	}
	return crc & 0xFFFFFF
}

// firstPacket returns the tag and body of the first OpenPGP packet.
func firstPacket(data []byte) (int, []byte) {
	if len(data) < 2 || data[0]&0x80 == 0 {
		return 0, nil
	}
	var tag, size, header int
	if data[0]&0x40 != 0 {
		tag = int(data[0] & 0x3F)
		switch first := int(data[1]); {
		case first < 192:
			size, header = first, 2
		case first < 224 && len(data) > 2:
			size, header = (first-192)<<8+int(data[2])+192, 3
		case first == 255 && len(data) > 5:
			size, header = int(data[2])<<24|int(data[3])<<16|int(data[4])<<8|int(data[5]), 6
		default:
			return tag, nil
		}
	} else {
		tag = int(data[0]>>2) & 0x0F
		switch data[0] & 3 {
		case 0:
			size, header = int(data[1]), 2
		case 1:
			if len(data) < 3 {
				return tag, nil
			}
			size, header = int(data[1])<<8|int(data[2]), 3
		case 2:
			if len(data) < 5 {
				return tag, nil
			}
			size, header = int(data[1])<<24|int(data[2])<<16|int(data[3])<<8|int(data[4]), 5
		default:
			return tag, nil
		}
	}
	if size < 0 || header+size > len(data) {
		return tag, nil
	}
	return tag, data[header : header+size]
}

// packetAlgorithm reads the algorithm of a public key packet that gpg could
// not list, to tell an unsupported algorithm from a broken file.
func packetAlgorithm(data []byte) (int, bool) {
	tag, body := firstPacket(data)
	if tag != 6 || len(body) < 6 || body[0] < 4 || body[0] > 6 {
		return 0, false
	}
	return int(body[5]), true
}
