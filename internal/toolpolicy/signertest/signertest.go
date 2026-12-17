// Package signertest makes throwaway OpenPGP keys and signatures with the
// host's gpg for tests. It never touches the operator's keyring and no
// private key leaves the test's temporary home directory.
package signertest

import (
	"bytes"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/nativegate"
)

// Options choose the kind of key.
type Options struct {
	SigningSubkey bool
	Expired       bool
	CannotSign    bool
	// ExpiredSubkey makes, in 2020, a certify-only primary key that never
	// expires and a signing subkey that expires a day later. Signatures are
	// made at that time.
	ExpiredSubkey bool
}

type Signer struct {
	t           testing.TB
	home        string
	faked       []string
	Fingerprint string
	Armored     []byte
}

// Require ends the test when gpg or gpgv is absent, and fails it under
// make native.
func Require(t testing.TB) {
	t.Helper()
	for _, tool := range []string{"/usr/bin/gpg", "/usr/bin/gpgv", "/usr/bin/gpgconf"} {
		if _, err := os.Stat(tool); err != nil {
			nativegate.Missing(t, tool+" of gnupg2")
		}
	}
}

// New makes one key in a private home directory removed with the test.
func New(t testing.TB, uid string, o Options) *Signer {
	t.Helper()
	Require(t)
	home, err := os.MkdirTemp("", "bwgpg")
	if err != nil {
		t.Fatal(err)
	}
	s := &Signer{t: t, home: home}
	t.Cleanup(func() {
		_ = exec.Command("/usr/bin/gpgconf", "--homedir", home, "--kill", "all").Run()
		_ = os.RemoveAll(home)
	})
	if o.Expired || o.ExpiredSubkey {
		s.faked = []string{"--faked-system-time", "20200101T000000!"}
	}
	usage, expiry := "sign", "never"
	if o.SigningSubkey || o.CannotSign || o.ExpiredSubkey {
		usage = "cert"
	}
	if o.Expired {
		expiry = "1d"
	}
	s.gpg("--quick-gen-key", uid, "ed25519", usage, expiry)
	s.Fingerprint = s.primary()
	if o.SigningSubkey {
		s.gpg("--quick-add-key", s.Fingerprint, "ed25519", "sign", "never")
	}
	if o.ExpiredSubkey {
		s.gpg("--quick-add-key", s.Fingerprint, "ed25519", "sign", "1d")
	}
	s.Armored = s.gpg("--armor", "--export", s.Fingerprint)
	return s
}

// Revoke imports the key's revocation certificate and exports it again, so a
// signature made before still exists.
func (s *Signer) Revoke() {
	s.t.Helper()
	rev, err := os.ReadFile(filepath.Join(s.home, "openpgp-revocs.d", s.Fingerprint+".rev"))
	if err != nil {
		s.t.Fatal(err)
	}
	s.gpg("--import", s.file("revoke.asc", bytes.ReplaceAll(rev, []byte(":-----BEGIN"), []byte("-----BEGIN"))))
	s.Armored = s.gpg("--armor", "--export", s.Fingerprint)
}

// RevokeSubkey revokes the signing subkey and exports the key again, so a
// signature made before still exists.
func (s *Signer) RevokeSubkey() {
	s.t.Helper()
	s.gpgInput("key 1\nrevkey\ny\n0\n\ny\nsave\n", "--command-fd", "0", "--edit-key", s.Fingerprint)
	s.Armored = s.gpg("--armor", "--export", s.Fingerprint)
}

// AddSigningSubkey adds a new Ed25519 signing subkey at the real time, so
// the key can still sign beside a revoked or expired subkey.
func (s *Signer) AddSigningSubkey() {
	s.t.Helper()
	saved := s.faked
	s.faked = nil
	defer func() { s.faked = saved }()
	s.gpg("--quick-add-key", s.Fingerprint, "ed25519", "sign", "never")
	s.Armored = s.gpg("--armor", "--export", s.Fingerprint)
}

// ClearSign returns a cleartext-signed message that holds data.
func (s *Signer) ClearSign(data []byte) []byte {
	s.t.Helper()
	return s.gpg("--local-user", s.Fingerprint, "--output", "-", "--clearsign", s.file("message", data))
}

// Binary is the key's export without armor, for tests that edit packets.
func (s *Signer) Binary() []byte { return s.gpg("--export", s.Fingerprint) }

func (s *Signer) gpgInput(input string, args ...string) {
	s.t.Helper()
	base := []string{"--homedir", s.home, "--batch", "--no-tty", "--pinentry-mode", "loopback", "--passphrase", ""}
	cmd := exec.Command("/usr/bin/gpg", append(base, args...)...)
	cmd.Env = []string{"GNUPGHOME=" + s.home, "HOME=" + s.home, "LC_ALL=C", "PATH=/usr/bin:/bin"}
	cmd.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		s.t.Fatalf("gpg %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
}

func (s *Signer) gpg(args ...string) []byte {
	s.t.Helper()
	base := []string{"--homedir", s.home, "--batch", "--no-tty", "--pinentry-mode", "loopback", "--passphrase", ""}
	cmd := exec.Command("/usr/bin/gpg", append(append(base, s.faked...), args...)...)
	cmd.Env = []string{"GNUPGHOME=" + s.home, "HOME=" + s.home, "LC_ALL=C", "PATH=/usr/bin:/bin"}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		s.t.Fatalf("gpg %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	return out
}

func (s *Signer) primary() string {
	for line := range strings.SplitSeq(string(s.gpg("--with-colons", "--list-keys")), "\n") {
		if f := strings.Split(line, ":"); f[0] == "fpr" && len(f) > 9 {
			return f[9]
		}
	}
	s.t.Fatal("no fingerprint")
	return ""
}

// Sign returns an armored detached signature over data.
func (s *Signer) Sign(data []byte) []byte {
	s.t.Helper()
	file := filepath.Join(s.home, "data")
	if err := os.WriteFile(file, data, 0600); err != nil {
		s.t.Fatal(err)
	}
	return s.gpg("--armor", "--local-user", s.Fingerprint, "--output", "-", "--detach-sign", file)
}

// SignMessage returns a binary signed message that holds data, the shape of
// Red Hat's sha256sum.txt.gpg.
func (s *Signer) SignMessage(data []byte) []byte {
	s.t.Helper()
	file := filepath.Join(s.home, "message")
	if err := os.WriteFile(file, data, 0600); err != nil {
		s.t.Fatal(err)
	}
	return s.gpg("--local-user", s.Fingerprint, "--output", "-", "--sign", file)
}

// Secret returns the armored secret key, for refusal tests only.
func (s *Signer) Secret() []byte { return s.gpg("--armor", "--export-secret-keys", s.Fingerprint) }

// Both exports this key and other into one armored block.
func (s *Signer) Both(other *Signer) []byte {
	s.gpg("--import", other.file("other.asc", other.Armored))
	return s.gpg("--armor", "--export", s.Fingerprint, other.Fingerprint)
}

func (s *Signer) file(name string, data []byte) string {
	file := filepath.Join(s.home, name)
	if err := os.WriteFile(file, data, 0600); err != nil {
		s.t.Fatal(err)
	}
	return file
}

// Armor wraps raw packets as a public key block without a checksum.
func Armor(packets []byte) []byte {
	return []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n" + base64.StdEncoding.EncodeToString(packets) + "\n-----END PGP PUBLIC KEY BLOCK-----\n")
}
