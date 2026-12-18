package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/nativefs"
)

// Holder is what the exclusive operation lock records about its owner. The
// file is advisory text for a refused command: the flock alone excludes.
type Holder struct {
	PID       int       `json:"pid"`
	Command   string    `json:"command"`
	Operation string    `json:"operation,omitempty"`
	Started   time.Time `json:"started"`
}

// BusyError reports a held lock. It still matches syscall.EWOULDBLOCK.
type BusyError struct {
	Code   string
	Holder *Holder
	Stale  bool
}

func (e *BusyError) Unwrap() error { return syscall.EWOULDBLOCK }

func (e *BusyError) Error() string {
	h := e.Holder
	if h == nil {
		return e.Code + ": another command holds the context, wait for it to end and run this command again"
	}
	what := "bootwright " + h.Command
	if h.Command == "" {
		what = "a command"
	}
	detail := fmt.Sprintf("process %d", h.PID)
	if h.Operation != "" {
		detail = "operation " + h.Operation + ", " + detail
	}
	started := ""
	if !h.Started.IsZero() {
		started = " since " + h.Started.UTC().Format(time.RFC3339)
	}
	next := "wait for it to end and run this command again"
	if h.Operation != "" {
		next += ", or inspect it with bootwright operation show --id " + h.Operation
	}
	if e.Stale {
		return fmt.Sprintf("%s: %s (%s) is recorded as the holder%s but is not running; its hold remains with a worker it left behind, which Bootwright does not break, %s", e.Code, what, detail, started, next)
	}
	return fmt.Sprintf("%s: %s (%s) holds the context%s, %s", e.Code, what, detail, started, next)
}

// ContextBusy is the refusal of a command that changes what every
// operation rests on.
func ContextBusy(err error) error {
	var busy *BusyError
	if errors.As(err, &busy) {
		moved := *busy
		moved.Code = "safety.context-busy"
		return &moved
	}
	return err
}

func (c Context) holderPath() string { return filepath.Join(c.dir, "operations.holder") }

func (c Context) readHolder() (*Holder, error) {
	data, err := nativefs.ReadPrivate(c.holderPath())
	if err != nil {
		return nil, err
	}
	var h Holder
	if err = json.Unmarshal(data, &h); err != nil || h.PID <= 0 {
		return nil, errors.New("holder record unreadable")
	}
	return &h, nil
}

func (c Context) busy() error {
	busy := &BusyError{Code: "safety.object-busy"}
	if h, err := c.readHolder(); err == nil {
		busy.Holder = h
		busy.Stale = errors.Is(syscall.Kill(h.PID, 0), syscall.ESRCH)
	}
	return busy
}

func (c Context) writeHolder(h Holder) {
	if data, err := json.Marshal(h); err == nil {
		_ = writeFile(c.holderPath(), data)
	}
}

// NoteOperation adds the operation id to the record that this process wrote
// when it took the operation lock.
func (c Context) NoteOperation(id string) {
	if h, err := c.readHolder(); err == nil && h.PID == os.Getpid() && id != "" {
		h.Operation = id
		c.writeHolder(*h)
	}
}

func holderCommand(command string) string {
	return strings.TrimPrefix(strings.TrimSpace(command), "bootwright ")
}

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

// RunningOperation identifies which log to follow. The holder record is
// advisory and only meaningful while the operation lock is held.
func (c Context) RunningOperation(id string) bool {
	release, err := c.Inspect()
	if err == nil {
		release()
		return false
	}
	var busy *BusyError
	return id != "" && errors.As(err, &busy) && busy.Holder != nil && busy.Holder.Operation == id
}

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
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, c.busy()
		}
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
	if !readOnly && name == "operations" {
		c.writeHolder(Holder{PID: os.Getpid(), Command: holderCommand(c.command), Started: time.Now().UTC()})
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

var contextBusy = errors.New("safety.object-busy: a command of this context holds its lock, wait for it to end and retry")

// HoldAll proves that no process, of any build, holds a lock of the context
// and keeps every lock until release. It reads no record.
func (c Context) HoldAll() (func(), error) {
	release, err := holdLocks(c.dir)
	if err != nil {
		return nil, err
	}
	if id, err := nativefs.ReadPrivate(filepath.Join(c.dir, "id")); err != nil || string(id) != c.ID {
		release()
		return nil, os.ErrNotExist
	}
	return release, nil
}

func holdLocks(dir string) (func(), error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var held []*os.File
	release := func() {
		for _, f := range held {
			f.Close()
		}
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".lock") || !entry.Type().IsRegular() {
			continue
		}
		f, err := nativefs.OpenNoFollow(filepath.Join(dir, entry.Name()), syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY)
		if err == nil {
			if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				f.Close()
			}
		}
		if err != nil {
			release()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, contextBusy
			}
			return nil, err
		}
		held = append(held, f)
	}
	return release, nil
}
