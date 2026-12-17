package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/crmarques/bootwright/internal/nativefs"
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

// Inspect locks existing records without creating or changing a context.
func (c Context) Inspect() (func(), error) { return c.lock("operations", true) }

// OperationLock lets a supervised adapter inherit the very same file
// description. A dying controller cannot release the adapter's lock.
func (c Context) OperationLock() (*os.File, error) {
	return c.lockFile("operations", false)
}

func (c Context) lockFile(name string, readOnly bool) (*os.File, error) {
	f, err := nativefs.OpenPrivate(filepath.Join(c.dir, name+".lock"), false)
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
	if id, err := nativefs.ReadPrivate(filepath.Join(c.dir, "id")); err != nil || string(id) != c.ID {
		f.Close()
		return nil, os.ErrNotExist
	}
	return f, nil
}

// Input changes use Git compare-and-swap and can proceed during apply.
// Only a consistent archive snapshot excludes a concurrent publication.
func (c Context) EditCopy() (func(), error) {
	release, err := c.lock("snapshot", true)
	if err != nil {
		return nil, err
	}
	if err = c.CheckReplacement(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

var ErrReplacementPending = errors.New("apply.pending-object: complete the reviewed replacement before changing the context")

// Check under the relevant snapshot, operation or keyring lock. Recording
// a replacement takes all three locks, so a competing edit cannot slip in.
func (c Context) CheckReplacement() error {
	state, err := c.Records()
	if err != nil {
		return err
	}
	if state.OpenIntents().HasReplacement() {
		return ErrReplacementPending
	}
	return nil
}

// RequireActive prevents normal remote calls through restored credentials.
// Recovery itself has its own, independently reviewed entry point.
func (c Context) RequireActive() error {
	point, err := c.Recovery()
	if err != nil {
		return err
	}
	if point != nil {
		return errors.New("state.recovery-required: complete controller recovery before contacting targets")
	}
	return c.CheckReplacement()
}
