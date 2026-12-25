package controller

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
)

// key is the key file of one extension.
type key struct {
	host Host
	file string
	bad  map[string]string // the fingerprint of each key and subkey, and why it counts no more; empty when it does
}

// key reads the key file and refuses one that vouches for nothing (CONTROLLER-86).
func (h Host) key(ctx context.Context, extension string) (*key, error) {
	k := &key{host: h, file: h.keyFile(extension), bad: map[string]string{}}
	refuse := func(format string, args ...any) error {
		e := fail.New("downloads.no-key", format, args...)
		e.Next = "Get the key from the vendor, compare its fingerprint as `bootwright extension show --name " + extension +
			"` says, and put it into " + k.file + "."
		return e
	}
	if _, err := os.Stat(k.file); errors.Is(err, fs.ErrNotExist) {
		return nil, refuse("the key of the vendor is missing: %s", k.file)
	}
	if err := h.trusted(k.file); err != nil {
		return nil, err
	}
	home, err := os.MkdirTemp("", "bootwright-key-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	out, err := h.run(ctx, nil, "gpg", "--homedir", home, "--batch", "--no-options", "--no-autostart", "--with-colons", "--show-keys", k.file)
	if ctx.Err() != nil {
		return nil, err
	}
	usable, state := false, ""
	for line := range strings.SplitSeq(out, "\n") {
		field := strings.Split(line, ":")
		switch {
		case len(field) < 10:
		case field[0] == "sec" || field[0] == "ssb":
			return nil, refuse("%s holds a private key", k.file)
		case field[0] == "pub" || field[0] == "sub":
			state = map[string]string{"e": "expired", "r": "revoked", "i": "not valid", "d": "disabled"}[field[1]]
			usable = usable || state == ""
		case field[0] == "fpr":
			k.bad[field[9]] = state
		}
	}
	if len(k.bad) == 0 {
		return nil, refuse("%s holds no public key that can be read", k.file)
	}
	if !usable {
		return nil, refuse("every key in %s is expired or revoked", k.file)
	}
	return k, nil
}

func notGenuine(d download, format string, args ...any) error {
	e := fail.New("downloads.signature", format, args...)
	e.Detail = []string{"program: " + d.tool + " " + d.version, "from: " + d.url}
	return e
}

// list gives the list of checksums that the key vouches for: the file, or what gpgv writes out of a signed message.
func (k *key) list(ctx context.Context, d download, folder string) (string, error) {
	list := filepath.Join(folder, d.list)
	if _, err := os.Stat(list); errors.Is(err, fs.ErrNotExist) {
		return "", notGenuine(d, "the signed list %s is missing", list)
	}
	home, err := os.MkdirTemp("", "bootwright-key-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(home)
	ring := filepath.Join(home, "ring")
	if out, err := k.host.run(ctx, nil, "gpg", "--homedir", home, "--batch", "--no-options", "--output", ring, "--dearmor", k.file); err != nil {
		if ctx.Err() == nil {
			err = notGenuine(d, "gpg cannot read %s: %s", k.file, out)
		}
		return "", err
	}
	// The state goes to a file of its own. So nothing that gpgv prints from the message can look like it.
	state, err := os.Create(filepath.Join(home, "state"))
	if err != nil {
		return "", err
	}
	defer state.Close()
	content := filepath.Join(home, "content")
	args := []string{"--homedir", home, "--status-fd", "3", "--keyring", ring}
	if d.signature != "" {
		content = list
		args = append(args, "--", filepath.Join(folder, d.signature), list)
	} else {
		args = append(args, "--output", content, "--", list)
	}
	cmd := exec.CommandContext(ctx, k.host.Program("gpgv"), args...)
	cmd.Env, cmd.ExtraFiles = []string{"LC_ALL=C.UTF-8", "HOME=" + home}, []*os.File{state}
	failed := cmd.Run() != nil
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	said, err := os.ReadFile(state.Name())
	if err != nil {
		return "", err
	}
	if reason := k.judge(string(said)); failed || reason != "" {
		if reason == "" {
			reason = "gpgv refuses it"
		}
		return "", notGenuine(d, "the signature of %s is not good: %s", list, reason)
	}
	file, err := os.Open(content)
	if err != nil {
		return "", err
	}
	defer file.Close()
	text, err := io.ReadAll(io.LimitReader(file, 1<<20))
	return string(text), err
}

// weakHash has the numbers of MD5, SHA-1 and RIPEMD-160 in OpenPGP. Two texts can have the same one.
var weakHash = []string{"1", "2", "3"}

// judge reads what gpgv says for programs. It wants exactly one good signature of a key that still counts. gpgv itself
// does not look whether a key is expired or revoked.
func (k *key) judge(said string) string {
	good := 0
	for line := range strings.Lines(said) {
		field := strings.Fields(strings.TrimPrefix(line, "[GNUPG:] "))
		if len(field) == 0 {
			continue
		}
		switch field[0] {
		case "BADSIG", "ERRSIG", "NO_PUBKEY":
			return "no key in " + k.file + " made it for this content"
		case "EXPSIG", "EXPKEYSIG", "REVKEYSIG":
			return "it, or its key, is expired or revoked"
		case "VALIDSIG":
			if len(field) < 11 || slices.Contains(weakHash, field[8]) {
				return "it uses a weak hash"
			}
			for _, fingerprint := range []string{field[1], field[10]} {
				if state, known := k.bad[fingerprint]; !known {
					return "the key " + fingerprint + " is not in " + k.file
				} else if state != "" {
					return "the key " + fingerprint + " is " + state
				}
			}
			good++
		}
	}
	if good != 1 {
		return "there must be exactly one signature"
	}
	return ""
}

var checksum = regexp.MustCompile(`^([0-9a-f]{64}) [ *](.+)$`)

// listed gives the SHA-256 of the download. Some file in the list must carry the version, because the list of another
// release is genuine too (CONTROLLER-68).
func listed(list string, d download) (string, error) {
	var sums []string
	right := false
	for line := range strings.Lines(list) {
		if m := checksum.FindStringSubmatch(strings.TrimRight(line, "\r\n")); m != nil {
			right = right || carries(m[2], d.version)
			if m[2] == d.file() {
				sums = append(sums, m[1])
			}
		}
	}
	if len(sums) != 1 {
		return "", notGenuine(d, "the signed list has %d lines for %s, not one", len(sums), d.file())
	}
	if !right {
		return "", notGenuine(d, "the signed list belongs to another version than %s", d.version)
	}
	return sums[0], nil
}

// carries says whether a file name has exactly this version in it, and not a longer one such as `4.2.1-rc.1`.
func carries(name, version string) bool {
	const after = `(-(x86_64|amd64|aarch64|arm64|ppc64le|s390x))?(\.(tar|tgz|gz|xz|bz2|zst|zip|rpm|exe|txt|json))*$`
	return regexp.MustCompile(`(^|[^0-9.])` + regexp.QuoteMeta(version) + after).MatchString(name)
}
