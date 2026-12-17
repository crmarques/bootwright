package protected

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright/internal/nativefs"
)

// owner is the uid and gid of a new administrator input or directory.
var owner = [2]int{0, 0}

// ErrBusy reports another writer of the administrator inputs.
var ErrBusy = errors.New("another command is writing /etc/bootwright")

// Lock takes the exclusive writer lock of the administrator inputs, without
// waiting. It creates the root as owner 0755 when absent.
func Lock() (func(), error) {
	if err := directories(root); err != nil {
		return nil, err
	}
	dir, err := os.Open(root)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", root, ErrMissing)
	}
	if syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		dir.Close()
		return nil, ErrBusy
	}
	return func() { dir.Close() }, nil
}

// directories creates each missing directory from the root down to dir as
// owner 0755 and then holds the whole path to the file checks of SAFETY-49.
func directories(dir string) error {
	rel, err := filepath.Rel(filepath.Dir(root), dir)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("%s: %w", dir, ErrMissing)
	}
	current := filepath.Dir(root)
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		if err := os.Mkdir(current, 0o755); err == nil {
			if err = os.Chown(current, owner[0], owner[1]); err != nil {
				return err
			}
			if err = os.Chmod(current, 0o755); err != nil {
				return err
			}
		} else if !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	info, err := guard.Walk(dir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%s: %w", dir, ErrMissing)
	}
	return nil
}

// ReplaceInput writes the administrator input name (CONTROLLER-48): a new
// file in the same directory with the owner and mode of the file it
// replaces, or owner 0644 for a new file, synced and renamed into place.
// A failure leaves the previous file and no partial one.
func ReplaceInput(ctx context.Context, name string, data []byte) error {
	file := filepath.Join(root, name)
	if !filepath.IsLocal(name) {
		return fmt.Errorf("%s: %w", file, ErrMissing)
	}
	dir := filepath.Dir(file)
	if err := directories(dir); err != nil {
		return err
	}
	handle, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer handle.Close()
	how := nativefs.Publication{Prefix: ".bootwright-", Mode: 0o644, Owner: &owner}
	if info, err := handle.Lstat(filepath.Base(file)); err == nil {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.Mode().IsRegular() || guard.AdmitsInfo(info) != nativefs.Admitted {
			return fmt.Errorf("%s: %w", file, ErrMissing)
		}
		how.Mode, how.Owner = info.Mode().Perm(), &[2]int{int(stat.Uid), int(stat.Gid)}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nativefs.Publish(ctx, handle, filepath.Base(file), data, how)
}

// RemoveInput removes the administrator input name and syncs its directory.
// An absent file is not an error.
func RemoveInput(name string) error {
	file := filepath.Join(root, name)
	if !filepath.IsLocal(name) {
		return fmt.Errorf("%s: %w", file, ErrMissing)
	}
	dir := filepath.Dir(file)
	if info, err := guard.Walk(dir); err != nil || !info.IsDir() {
		if _, statErr := os.Lstat(dir); errors.Is(statErr, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("%s: %w", dir, ErrMissing)
	}
	handle, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer handle.Close()
	if err = handle.Remove(filepath.Base(file)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	synced, err := handle.Open(".")
	if err != nil {
		return err
	}
	defer synced.Close()
	return synced.Sync()
}
