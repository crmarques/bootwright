package controller

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
)

// Unpacked gives the path of Helm or Kustomize, which are part of the build (CONTROLLER-90). It compares the unpacked
// program with the build before each use, and unpacks it again when somebody changed it. The folder has the digest of the
// program in its name, so a new build with the same Helm takes no more space.
func Unpacked(build fs.FS, name, base string) (string, error) {
	packed := ".cache/render/" + name
	sum, err := fs.ReadFile(build, packed+".sha256")
	if err != nil {
		e := fail.New("internal", "this build of Bootwright has no %s", name)
		e.Next = "Build it with `make build`."
		return "", e
	}
	want, _, _ := strings.Cut(string(sum), " ")
	folder := filepath.Join(base, want[:min(32, len(want))])
	program := filepath.Join(folder, name)
	if same(program, want) {
		return program, nil
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	data, err := build.Open(packed + ".gz")
	if err != nil {
		return "", err
	}
	defer data.Close()
	plain, err := gzip.NewReader(data)
	if err != nil {
		return "", err
	}
	// Always a new file: somebody could still hold the old one open, and write into it.
	out, err := os.CreateTemp(folder, ".unfinished-")
	if err != nil {
		return "", err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, hash), plain)
	if err := errors.Join(err, out.Chmod(0o700), out.Sync(), out.Close()); err != nil {
		return "", err
	}
	if hex.EncodeToString(hash.Sum(nil)) != want {
		return "", fail.New("internal", "the %s in this build of Bootwright has another SHA-256 than the build says", name)
	}
	return program, os.Rename(out.Name(), program)
}

// same says whether a program is a file of this account with this SHA-256.
func same(program, want string) bool {
	info, err := os.Lstat(program)
	if err != nil || info.Mode() != 0o700 || ownerOf(info) != os.Geteuid() {
		return false
	}
	file, err := os.Open(program)
	if err != nil {
		return false
	}
	defer file.Close()
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	return err == nil && hex.EncodeToString(hash.Sum(nil)) == want
}
