package toolpolicy

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativeexec"
)

type failure struct {
	check string
	err   error
}

func (f *failure) Error() string { return f.err.Error() }
func (f *failure) Unwrap() error { return f.err }

func signatureFailed(check string) error {
	return &failure{check, diagnostics.ErrSignatureFailed.Detail(check)}
}

// FailedCheck returns the check that a trust.signature-failed error of this
// package names, so a caller can add the artifact and the signer.
func FailedCheck(err error) string {
	var f *failure
	if errors.As(err, &f) {
		return f.check
	}
	return ""
}

// VerifyFile checks one detached signature over the file data with the key
// of one signer (CONTROLLER-47 steps 1 to 3). Every failure is
// trust.signature-failed naming the check, never the output of gpg.
func VerifyFile(ctx context.Context, key []byte, fpr string, signature []byte, data string) error {
	k, err := signingKey(ctx, key)
	if err != nil {
		return err
	}
	return k.verify(ctx, fpr, signature, data)
}

// VerifySigned checks one signed OpenPGP message, such as Red Hat's
// sha256sum.txt.gpg, with the key of one signer and returns only the content
// that gpgv wrote out of it, at most MaxLayoutSize bytes (CONTROLLER-47).
func VerifySigned(ctx context.Context, key []byte, fpr string, message []byte) ([]byte, error) {
	k, err := signingKey(ctx, key)
	if err != nil {
		return nil, err
	}
	return k.signedContent(ctx, fpr, message)
}

func signingKey(ctx context.Context, key []byte) (inspected, error) {
	k, err := inspect(ctx, key)
	switch {
	case ctx.Err() != nil:
		return k, ctx.Err()
	case err == missingGnuPG:
		return k, err
	case err != nil:
		return k, signatureFailed("the signer's key file is no longer one usable signing key")
	}
	return k, nil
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
	_, err := k.gpgv(ctx, fpr, signature, data)
	return err
}

func (k inspected) signedContent(ctx context.Context, fpr string, message []byte) ([]byte, error) {
	return k.gpgv(ctx, fpr, message, "")
}

// gpgv runs /usr/bin/gpgv with a keyring of exactly this key. With data it
// checks a detached signature over data; without, it checks a signed message
// and returns the content gpgv writes, bounded so a compressed message
// cannot grow past MaxLayoutSize.
func (k inspected) gpgv(ctx context.Context, fpr string, signature []byte, data string) ([]byte, error) {
	switch {
	case k.Fingerprint != fpr:
		return nil, signatureFailed("the signer's key file no longer has the declared fingerprint")
	case k.revoked:
		return nil, signatureFailed("the signer's key is revoked")
	case k.expired:
		return nil, signatureFailed("the signer's key has expired")
	}
	gpgv, err := nativeexec.Qualify(gpgvPath)
	if err != nil {
		return nil, missingGnuPG
	}
	dir, err := os.MkdirTemp("", "bootwright-gpgv-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ring, sig := filepath.Join(dir, "signer.gpg"), filepath.Join(dir, "signature")
	if err = os.WriteFile(ring, k.binary, 0600); err != nil {
		return nil, err
	}
	if err = os.WriteFile(sig, signature, 0600); err != nil {
		return nil, err
	}
	// Status lines go to their own file on fd 3, so nothing that gpgv echoes
	// from the message on stderr or stdout can pose as a status line.
	statusFile, err := os.OpenFile(filepath.Join(dir, "status"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	defer statusFile.Close()
	content := nativeexec.Refusing(MaxLayoutSize)
	command := nativeexec.Command{Path: gpgv, Env: gnupgEnv(dir), Dir: dir, ExtraFiles: []*os.File{statusFile}}
	command.Args = []string{"--homedir", dir, "--status-fd", "3", "--keyring", ring}
	if data != "" {
		command.Args = append(command.Args, "--", sig, data)
	} else {
		command.Stdout = content
		command.Args = append(command.Args, "--output", "-", "--", sig)
	}
	result := nativeexec.Run(ctx, command)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if content.Overflowed() {
		return nil, signatureFailed("the signed checksum list is larger than 1 MiB")
	}
	status, err := readBounded(statusFile, 64<<10)
	if err != nil || !result.Succeeded() || !validSignature(status, fpr) {
		return nil, signatureFailed("gpgv reports no good signature by the declared key")
	}
	if data == "" && content.Len() == 0 {
		return nil, signatureFailed("the signed message holds no checksum list")
	}
	return content.Bytes(), nil
}

func readBounded(f *os.File, limit int64) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return "", errors.New("status too large")
	}
	return string(data), nil
}

var badStatus = map[string]bool{"BADSIG": true, "ERRSIG": true, "EXPSIG": true, "EXPKEYSIG": true, "REVKEYSIG": true, "NO_PUBKEY": true}

// weakHash holds the OpenPGP hash algorithm ids of MD5, SHA-1 and
// RIPEMD-160, which a collision lets a signature cover other bytes.
var weakHash = map[string]bool{"1": true, "2": true, "3": true}

// validSignature accepts one VALIDSIG whose primary key fingerprint, its
// last field, is the declared one, whose hash algorithm, its eighth field
// after the keyword, is not weak, and no status that reports a problem.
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
			if len(fields) < 11 || fields[len(fields)-1] != fpr || weakHash[fields[8]] {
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
