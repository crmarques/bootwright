package call

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// UnpackedBase is the folder for Unpack in production.
const UnpackedBase = "/var/lib/bootwright/runtime"

// Unpack writes the files of the build that modules need to `<base>/<digest>/` and gives this folder, for Place.Files:
// `runtime`, `extensions` and `addons`, without tests. It does so once for each build. The folder is there complete or
// not at all, also when the command is killed or when several commands do it at the same time. A folder that somebody
// changed is written again.
func Unpack(files fs.FS, base string) (string, error) {
	contents, names := map[string][]byte{}, []string(nil)
	digest := sha256.New()
	for _, top := range []string{"addons", "extensions", "runtime"} {
		err := fs.WalkDir(files, top, func(name string, entry fs.DirEntry, err error) error {
			switch {
			case errors.Is(err, fs.ErrNotExist) && name == top:
				return fs.SkipDir
			case err != nil:
				return err
			case entry.IsDir() && (entry.Name() == "tests" || entry.Name() == "__pycache__"):
				return fs.SkipDir
			case entry.IsDir() || name == "runtime/bootwright/testing.py": // that one is only for tests
				return nil
			}
			data, err := fs.ReadFile(files, name)
			names, contents[name] = append(names, name), data
			fmt.Fprintf(digest, "%s\x00%d\x00%s", name, len(data), data)
			return err
		})
		if err != nil {
			return "", err
		}
	}
	folder := filepath.Join(base, hex.EncodeToString(digest.Sum(nil)[:16]))
	if holds(folder, contents) {
		return folder, nil
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	lock, err := os.Open(base)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return "", err
	}
	if holds(folder, contents) {
		return folder, nil // another command was faster
	}
	unfinished := filepath.Join(base, "unfinished")
	if err := errors.Join(os.RemoveAll(unfinished), os.RemoveAll(folder)); err != nil {
		return "", err
	}
	for _, name := range names {
		path := filepath.Join(unfinished, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(path, contents[name], 0o644); err != nil {
			return "", err
		}
	}
	// After a crash, the folder must not be there with empty files.
	if err := unix.Syncfs(int(lock.Fd())); err != nil {
		return "", err
	}
	if err := os.Rename(unfinished, folder); err != nil {
		return "", err
	}
	return folder, lock.Sync()
}

// holds says whether a folder has exactly these files. One more counts too, because Python could import it.
func holds(folder string, contents map[string][]byte) bool {
	if info, err := os.Lstat(folder); err != nil || !info.IsDir() {
		return false
	}
	found := map[string][]byte{}
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			return errors.New("no file")
		}
		found[strings.TrimPrefix(path, folder+"/")], err = os.ReadFile(path)
		return err
	})
	return err == nil && maps.EqualFunc(found, contents, bytes.Equal)
}
