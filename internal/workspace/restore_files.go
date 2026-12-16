package workspace

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// A directory rename publishes the snapshot. Flush its contents first,
// including Git packfiles and copied keys.
func syncRestoredTree(ctx context.Context, root string) error {
	return prepareRestoredTree(ctx, root, true)
}

// CopyFS uses the caller's umask. Restrict the staged files before
// reading them, then flush the finished tree only once at publication.
func prepareRestoredTree(ctx context.Context, root string, flush bool) error {
	var dirs []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			if flush {
				dirs = append(dirs, path)
			}
			return os.Chmod(path, 0700)
		}
		if !entry.Type().IsRegular() {
			return invalidBackup
		}
		if !flush {
			return os.Chmod(path, 0600)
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
