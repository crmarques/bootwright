package workspace

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// A directory rename publishes the snapshot. Flush its contents first,
// including Git packfiles and copied keys. CopyFS creates files with the
// caller's umask, so restrict the staged tree before publishing it.
func syncRestoredTree(ctx context.Context, root string) error {
	var dirs []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			dirs = append(dirs, path)
			return os.Chmod(path, 0700)
		}
		if !entry.Type().IsRegular() {
			return invalidBackup
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return invalidBackup
		}
		if err = f.Chmod(info.Mode().Perm() & 0600); err != nil {
			return err
		}
		return f.Sync()
	})
	if err != nil {
		return err
	}
	for _, dir := range slices.Backward(dirs) {
		if err = syncDir(dir); err != nil {
			return err
		}
	}
	return ctx.Err()
}
