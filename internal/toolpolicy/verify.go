package toolpolicy

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativeexec"
)

func signatureFailed(check string) error { return diagnostics.ErrSignatureFailed.Detail(check) }

// VerifyFile checks one detached signature over the file data with the key
// of one signer (CONTROLLER-47 steps 1 to 3). Every failure is
// trust.signature-failed naming the check, never the output of gpg.
func VerifyFile(ctx context.Context, key []byte, fpr string, signature []byte, data string) error {
	k, err := inspect(ctx, key)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == missingGnuPG {
			return err
		}
		return signatureFailed("the signer's key file is no longer one usable signing key")
	}
	return k.verify(ctx, fpr, signature, data)
}

// VerifyBytes is VerifyFile over bytes in memory, such as a checksum list.
func VerifyBytes(ctx context.Context, key []byte, fpr string, signature, data []byte) error {
	return withFile(data, func(file string) error { return VerifyFile(ctx, key, fpr, signature, file) })
}

func withFile(data []byte, use func(string) error) error {
	dir, err := os.MkdirTemp("", "bootwright-gpgv-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "data")
	if err = os.WriteFile(file, data, 0600); err != nil {
		return err
	}
	return use(file)
}

func (k inspected) verify(ctx context.Context, fpr string, signature []byte, data string) error {
	switch {
	case k.Fingerprint != fpr:
		return signatureFailed("the signer's key file no longer has the declared fingerprint")
	case k.revoked:
		return signatureFailed("the signer's key is revoked")
	case k.expired:
		return signatureFailed("the signer's key has expired")
	}
	gpgv, err := nativeexec.Qualify(gpgvPath)
	if err != nil {
		return missingGnuPG
	}
	dir, err := os.MkdirTemp("", "bootwright-gpgv-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ring, sig := filepath.Join(dir, "signer.gpg"), filepath.Join(dir, "signature")
	if err = os.WriteFile(ring, k.binary, 0600); err != nil {
		return err
	}
	if err = os.WriteFile(sig, signature, 0600); err != nil {
		return err
	}
	status := nativeexec.Refusing(64 << 10)
	result := nativeexec.Run(ctx, nativeexec.Command{
		Path: gpgv, Env: gnupgEnv(dir), Dir: dir, Stdout: status,
		Args: []string{"--homedir", dir, "--status-fd", "1", "--keyring", ring, "--", sig, data},
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !result.Succeeded() || status.Overflowed() || !validSignature(status.String(), fpr) {
		return signatureFailed("gpgv reports no good signature by the declared key")
	}
	return nil
}

var badStatus = map[string]bool{"BADSIG": true, "ERRSIG": true, "EXPSIG": true, "EXPKEYSIG": true, "REVKEYSIG": true, "NO_PUBKEY": true}

// validSignature accepts one VALIDSIG whose primary key fingerprint, its
// last field, is the declared one, and no status that reports a problem.
func validSignature(status, fpr string) bool {
	valid := 0
	for line := range strings.SplitSeq(status, "\n") {
		fields := strings.Fields(strings.TrimPrefix(line, "[GNUPG:] "))
		if !strings.HasPrefix(line, "[GNUPG:] ") || len(fields) == 0 {
			continue
		}
		if badStatus[fields[0]] {
			return false
		}
		if fields[0] == "VALIDSIG" {
			if len(fields) < 11 || fields[len(fields)-1] != fpr {
				return false
			}
			valid++
		}
	}
	return valid == 1
}

var checksumLine = regexp.MustCompile(`^([0-9a-f]{64}) [ *](.+)$`)

// ListedDigest reads a GNU sha256sum list strictly and returns the digest on
// the one line that names file exactly (CONTROLLER-47 step 4).
func ListedDigest(list []byte, file string) (string, error) {
	text := string(list)
	if strings.ContainsRune(text, '\r') || strings.ContainsRune(text, 0) {
		return "", signatureFailed("the checksum list is malformed")
	}
	var digest string
	found := 0
	for line := range strings.SplitSeq(text, "\n") {
		if line == "" {
			continue
		}
		m := checksumLine.FindStringSubmatch(line)
		if m == nil {
			return "", signatureFailed("the checksum list is malformed")
		}
		if m[2] == file {
			digest = m[1]
			found++
		}
	}
	if found != 1 {
		return "", signatureFailed("the checksum list does not name " + file + " exactly once")
	}
	return digest, nil
}
