package workspace

import (
	"os"
	"path/filepath"
	"syscall"
)

// Stable lock files are created when the context is born. A preview only
// opens them read-only. Atomic record replacement never changes their inode.
func (c Context) lock(name string, readOnly bool) (func(), error) {
	f, err := c.lockFile(name, readOnly)
	if err != nil {
		return nil, err
	}
	return func() { f.Close() }, nil
}

// OperationLock lets a supervised adapter inherit the very same file
// description. A dying controller cannot release the adapter's lock.
func (c Context) OperationLock() (*os.File, error) {
	return c.lockFile("operations", false)
}

func (c Context) lockFile(name string, readOnly bool) (*os.File, error) {
	f, err := os.Open(filepath.Join(c.dir, name+".lock"))
	if err != nil {
		return nil, err
	}
	mode := syscall.LOCK_EX
	if readOnly {
		mode = syscall.LOCK_SH
	}
	if err = syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	// A same-owner restore may have exchanged directories after Open.
	// The old descriptor cannot serialize access to the new tree.
	current, statErr := os.Lstat(filepath.Join(c.dir, name+".lock"))
	held, heldErr := f.Stat()
	if statErr != nil || heldErr != nil || !current.Mode().IsRegular() || !os.SameFile(current, held) {
		f.Close()
		return nil, os.ErrNotExist
	}
	if id, err := os.ReadFile(filepath.Join(c.dir, "id")); err != nil || string(id) != c.ID {
		f.Close()
		return nil, os.ErrNotExist
	}
	return f, nil
}

// Input changes use Git compare-and-swap and can proceed during apply.
// Only a consistent archive snapshot excludes a concurrent publication.
func (c Context) EditCopy() (func(), error) { return c.lock("snapshot", true) }
