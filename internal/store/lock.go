package store

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/git"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// Writer is a context that this process alone may change. Units that run in parallel can share it.
type Writer struct {
	*Context
	lock *os.File
	keys sync.Mutex
}

// holder is the content of the lock file. It only serves the message for others: the lock itself is the one of the
// kernel, which ends with the process.
type holder struct {
	Command string    `json:"command"`
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
}

// Lock lets one command change the context, or refuses with the name of the one that does (CONTEXT-5).
func (c *Context) Lock(command string) (*Writer, error) {
	f, err := lockFolder(c.dir, command)
	if err != nil {
		return nil, err
	}
	w := &Writer{Context: c, lock: f}
	// Another command can have deleted the context, and a new one can have its name.
	now, err := c.store.read(c.Name)
	if err == nil && now.ID != c.ID {
		err = noContext("the context %s was deleted, and another one has its name now", c.Name)
	}
	if err == nil {
		err = errors.Join(removeUnfinished(c.dir), removeUnfinished(c.path("records")))
	}
	if err == nil {
		if err = git.Recover(c.path("commits.git")); git.Busy(err) {
			err = cmp.Or(worksOn(c.dir, f), error(fail.New("context.busy", "another process works in %s", c.path("commits.git"))))
		} else if err != nil {
			err = damaged(c.path("commits.git"), err)
		}
	}
	if err != nil {
		w.Unlock()
		return nil, err
	}
	return w, nil
}

// Unlock ends the right to write. The end of the process does the same.
func (w *Writer) Unlock() { unlock(w.lock) }

func unlock(f *os.File) {
	if f != nil {
		f.Truncate(0)
		f.Close()
	}
}

func lockFolder(dir, command string) (*os.File, error) {
	path := filepath.Join(dir, "lock")
	for try := 0; ; try++ {
		f, err := openPrivate(path, unix.O_RDWR)
		if err != nil {
			e := damaged(path, err)
			if errors.Is(err, os.ErrNotExist) { // it holds nothing that could be lost
				e.Next = "When no command of Bootwright runs on this host, make the file again as root: `install -m 600 /dev/null " + path + "`."
			}
			return nil, e
		}
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			held, heldErr := f.Stat()
			now, nowErr := os.Lstat(path)
			if err := errors.Join(heldErr, nowErr); err != nil || !os.SameFile(held, now) {
				f.Close()
				return nil, damaged(path, os.ErrNotExist) // the context was deleted meanwhile
			}
			data, _ := json.Marshal(holder{command, os.Getpid(), time.Now().UTC().Truncate(time.Second)})
			err = f.Truncate(0)
			if err == nil {
				_, err = f.WriteAt(data, 0)
			}
			if err != nil {
				f.Close()
				return nil, err
			}
			return f, nil
		}
		h := readHolder(f)
		f.Close()
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return nil, err
		}
		// The other command has just begun, or is just ending. Or h is of one that was killed, and it is only Running, or a
		// program that the killed one was just starting: this has the lock too, until it runs.
		gone := h == nil || errors.Is(unix.Kill(h.PID, 0), unix.ESRCH)
		if try == 0 || gone && try < 100 {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		e := fail.New("context.busy", "another command works on the context %s", filepath.Base(dir))
		if !gone {
			e = fail.New("context.busy", "`bootwright %s` (process %d) works on the context %s since %s", h.Command, h.PID, filepath.Base(dir), h.Started.Format(time.RFC3339))
		}
		e.Next = "Wait for its end, then run the command again."
		return nil, e
	}
}

func readHolder(f *os.File) *holder {
	data, err := io.ReadAll(io.NewSectionReader(f, 0, 4096))
	var h holder
	if err != nil || json.Unmarshal(data, &h) != nil {
		return nil
	}
	return &h
}

// Running names the command that changes the context now, for `status`.
func (c *Context) Running() (command string, since time.Time) {
	f, err := openPrivate(c.path("lock"), unix.O_RDONLY)
	if err != nil {
		return "", since
	}
	defer f.Close()
	// The file of a killed command still names it.
	if h := readHolder(f); h != nil && inUse(c.path("lock")) {
		return h.Command, h.Started
	}
	return "", since
}

// Keyring gives every value of the context (SECRETS-26).
func (c *Context) Keyring() (keyring.Ring, error) {
	unreadable := func(name string, err error) error {
		e := damaged(c.path(name), err)
		e.Code = "secrets.keyring-unreadable"
		return e
	}
	key, err := readFile(c.path("key"))
	if err != nil {
		return nil, unreadable("key", err)
	}
	defer clear(key)
	sealed, err := readFile(c.path("keyring"))
	if err != nil {
		return nil, unreadable("keyring", err)
	}
	ring, err := keyring.Open(key, sealed, c.ID)
	if err != nil {
		return nil, unreadable("keyring", err)
	}
	return ring, nil
}

// ChangeKeyring gives the present values to a function and stores what it leaves. When the function or the write fails,
// the old values stay.
func (w *Writer) ChangeKeyring(change func(keyring.Ring) error) error {
	w.keys.Lock()
	defer w.keys.Unlock()
	ring, err := w.Keyring()
	if err != nil {
		return err
	}
	if err := change(ring); err != nil {
		return err
	}
	return w.saveKeyring(ring)
}

func (c *Context) saveKeyring(ring keyring.Ring) error {
	key, err := readFile(c.path("key"))
	if err != nil {
		return err
	}
	defer clear(key)
	sealed, err := ring.Seal(key, c.ID)
	if err != nil {
		return err
	}
	return writeFile(c.path("keyring"), sealed)
}
