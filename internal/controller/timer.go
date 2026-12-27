package controller

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store"
)

// The timer fetches the copies of the platform repositories (COPIES-1). Each context has one instance of the units. They
// start a copy of this program, because with SELinux systemd may not start one from the home directory of an operator.
const (
	timer   = "bootwright-copies@"
	service = `[Unit]
Description=Fetch the platform repositories of the Bootwright context %i

[Service]
Type=oneshot
ExecStart=/usr/local/libexec/bootwright/bootwright context fetch --context %i
TimeoutStartSec=1h
`
	// The first run is one minute after the start of the host, or of the timer.
	schedule = `[Unit]
Description=Fetch the platform repositories of the Bootwright context %i every 15 minutes

[Timer]
OnActiveSec=1min
OnUnitActiveSec=15min
RandomizedDelaySec=1min

[Install]
WantedBy=timers.target
`
)

// turn is how long KeepTimer waits for a command that adds or removes a context, and then for systemd. Variable only for
// the tests.
var turn = time.Minute

func (h Host) units() string { return h.Root + "/etc/systemd/system" }

func (h Host) started() string { return h.Root + "/usr/local/libexec/bootwright" }

// instance is the link that starts the timer of a context with the host. For `*` it is the pattern of all.
func (h Host) instance(context string) string {
	return h.units() + "/timers.target.wants/" + timer + context + ".timer"
}

// KeepTimer brings the timer of a context to the state that it must have (COPIES-6). The function says whether the
// timer is wanted, while no other command adds or removes a context. An interrupt ends only the wait for that. An error is
// only a note: the platform never needs the timer.
func (h Host) KeepTimer(ctx context.Context, name string, wanted func() (bool, error)) error {
	waits, cancel := context.WithTimeoutCause(ctx, turn, errors.New("another command adds or removes a context, and does not end"))
	defer cancel()
	release, err := (store.Store{Base: h.Base()}).ExclusiveIfThere(waits)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // `controller uninstall` was faster, and left nothing
	}
	if err != nil && ctx.Err() == nil && waits.Err() != nil {
		err = context.Cause(waits)
	}
	if err == nil {
		defer release()
		ctx, cancel := context.WithTimeoutCause(context.WithoutCancel(ctx), turn, errors.New("it does not end"))
		defer cancel()
		var want bool
		if want, err = wanted(); err == nil && want {
			err = h.startTimer(ctx, name)
		} else if err == nil {
			err = h.stopTimers(ctx, name)
		}
	}
	if err == nil {
		return nil
	}
	cause := fail.All(err)[0]
	e := fail.New("copies.no-timer", "The timer that fetches the copies of the context %s is not as it must be: %s", name, cause.Message)
	e.Detail, e.Next = cause.Detail, cause.Next
	return e
}

func (h Host) startTimer(ctx context.Context, name string) error {
	if err := os.MkdirAll(h.started(), 0o755); err != nil {
		return err
	}
	for _, folder := range []string{h.started(), h.units()} {
		if err := h.trusted(folder); err != nil {
			return err
		}
	}
	// A fetch of the timer can end after a newer build came to its place. It leaves these files alone.
	if own, err := h.byTimer(); err != nil {
		return err
	} else if !own {
		if err := h.writeTimer(ctx); err != nil {
			return err
		}
	}
	unit := timer + name + ".timer"
	if _, err := os.Lstat(h.instance(name)); err == nil {
		if _, err := h.run(ctx, nil, "systemctl", "is-active", "--quiet", unit); err == nil {
			return nil
		}
	}
	return h.systemctl(ctx, "enable", "--now", unit)
}

// byTimer says whether this process is a fetch that a timer has started.
func (h Host) byTimer() (bool, error) {
	running, err := os.Readlink(h.Root + "/proc/self/exe")
	if err != nil {
		return false, err
	}
	place, err := filepath.EvalSymlinks(h.started())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return filepath.Dir(running) == place, err
}

// writeTimer writes what all timers share, as far as it is not there.
func (h Host) writeTimer(ctx context.Context) error {
	program, err := os.Open(h.Root + "/proc/self/exe") // also when its file is gone or was replaced
	if err != nil {
		return err
	}
	defer program.Close()
	var changed []string
	for _, file := range []struct {
		path string
		mode os.FileMode
		data io.ReadSeeker
	}{
		{h.started() + "/bootwright", 0o755, program},
		{h.units() + "/" + timer + ".service", 0o644, strings.NewReader(service)},
		{h.units() + "/" + timer + ".timer", 0o644, strings.NewReader(schedule)},
	} {
		is, err := holds(file.path, file.mode, file.data)
		if err != nil {
			return err
		}
		if !is {
			if err := replace(file.path, file.mode, file.data); err != nil {
				return err
			}
			changed = append(changed, file.path)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	// A file keeps the label of the place where it was made.
	if out, err := h.run(ctx, nil, "restorecon", append([]string{"-F", h.started()}, changed...)...); err != nil {
		return said("restorecon", out, err)
	}
	return h.systemctl(ctx, "daemon-reload")
}

// stopTimers removes the timers of contexts, and with the last one what all share.
func (h Host) stopTimers(ctx context.Context, names ...string) error {
	for _, name := range names {
		if _, err := os.Lstat(h.instance(name)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := h.systemctl(ctx, "disable", "--now", timer+name+".timer"); err != nil {
			return err
		}
		// A fetch that waits for its server would go on without its unit. When this is that fetch, it ends by itself.
		own, err := h.byTimer()
		if err == nil && !own {
			err = h.systemctl(ctx, "stop", timer+name+".service")
		}
		if err != nil {
			return err
		}
		// A fetch that failed would stay in the list of failed units. Most did not.
		_, _ = h.run(ctx, nil, "systemctl", "reset-failed", timer+name+".service")
	}
	if others, err := filepath.Glob(h.instance("*")); err != nil || len(others) > 0 {
		return err
	}
	shared := h.timerFiles()
	for _, path := range shared {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	if len(shared) == 0 {
		return nil
	}
	return h.systemctl(ctx, "daemon-reload")
}

// timerFiles names what the timers share, as far as it is there.
func (h Host) timerFiles() (paths []string) {
	for _, path := range []string{h.units() + "/" + timer + ".timer", h.units() + "/" + timer + ".service", h.started()} {
		if _, err := os.Lstat(path); err == nil {
			paths = append(paths, path)
		}
	}
	return paths
}

// timers names the contexts that have a timer.
func (h Host) timers() (names []string, err error) {
	links, err := filepath.Glob(h.instance("*"))
	for _, link := range links {
		names = append(names, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(link), timer), ".timer"))
	}
	return names, err
}

func (h Host) systemctl(ctx context.Context, args ...string) error {
	if out, err := h.run(ctx, nil, "systemctl", args...); err != nil {
		return said("systemctl "+args[0], out, err)
	}
	return nil
}

func said(command, out string, err error) error {
	e := notReady("`%s` did not end well: %v", command, err)
	e.Detail = lastLines(out, 5)
	e.Next = "" // that of the caller
	return e
}

// holds says whether a file has this content and mode.
func holds(path string, mode os.FileMode, data io.ReadSeeker) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || info.Mode() != mode {
		return false, err
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	now, want := sha256.New(), sha256.New()
	_, err = io.Copy(now, file)
	_, err2 := io.Copy(want, data)
	_, err3 := data.Seek(0, io.SeekStart)
	return bytes.Equal(now.Sum(nil), want.Sum(nil)), errors.Join(err, err2, err3)
}

// replace puts a new file in the place of an old one in one step, so a program that runs from it goes on. Only one
// command at a time does it. So the new file can have a fixed name, and what a killed one left is used again.
func replace(path string, mode os.FileMode, data io.Reader) error {
	out, err := os.Create(path + ".new")
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, data)
	if err := cmp.Or(err, out.Chmod(mode), out.Sync(), out.Close()); err != nil {
		return fmt.Errorf("%s cannot be written: %w", path, err)
	}
	return os.Rename(out.Name(), path)
}
