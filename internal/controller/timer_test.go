package controller

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/store"
)

// timed has a fake `systemctl`, which knows only the timers that it starts. With the file `broken` nothing works.
func timed(t testing.TB) Host {
	t.Helper()
	h := fakeHost(t)
	root := "root='" + h.Root + "'\n"
	write(t, h.Root+"/usr/bin/systemctl", "#!/bin/sh\n"+root+`
echo "$*" >> "$root/systemctl.log"
[ ! -e "$root/broken" ] || { echo "Failed to connect to the bus"; exit 1; }
for unit; do :; done
wants="$root/etc/systemd/system/timers.target.wants"
case "$1" in
enable) [ -f "$root/etc/systemd/system/${unit%%@*}@.timer" ] && mkdir -p "$wants" "$root/active" && ln -sf ../any "$wants/$unit" && : > "$root/active/$unit" ;;
disable) rm "$wants/$unit" && rm -f "$root/active/$unit" ;;
is-active) [ -e "$root/active/$unit" ] ;;
esac
`, 0o755)
	write(t, h.Root+"/usr/sbin/restorecon", "#!/bin/sh\n"+root+`echo "$*" >> "$root/restorecon.log"`+"\n", 0o755)
	write(t, h.Root+"/home/op/bootwright", "the first build", 0o755)
	runs(t, h, h.Root+"/home/op/bootwright")
	ok(t, os.MkdirAll(h.Root+"/usr/local", 0o755))
	ok(t, os.MkdirAll(h.Root+"/etc/systemd/system", 0o755))
	ok(t, os.MkdirAll(h.Base()+"/contexts", 0o700))
	return h
}

// runs says which file the running program is.
func runs(t testing.TB, h Host, path string) {
	t.Helper()
	ok(t, os.MkdirAll(h.Root+"/proc/self", 0o755))
	_ = os.Remove(h.Root + "/proc/self/exe")
	ok(t, os.Symlink(path, h.Root+"/proc/self/exe"))
}

func always(wanted bool) func() (bool, error) { return func() (bool, error) { return wanted, nil } }

// asked gives the calls of `systemctl` that change something, since the last time.
func asked(t testing.TB, h Host) []string {
	t.Helper()
	data, err := os.ReadFile(h.Root + "/systemctl.log")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	ok(t, os.WriteFile(h.Root+"/systemctl.log", nil, 0o600))
	return slices.DeleteFunc(strings.Split(strings.TrimSpace(string(data)), "\n"), func(line string) bool {
		return line == "" || strings.HasPrefix(line, "is-active")
	})
}

func text(t testing.TB, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	ok(t, err)
	return string(data)
}

// Proves: COPIES-1, COPIES-6
func TestTheTimerExistsAsLongAsItIsWanted(t *testing.T) {
	ctx := t.Context()
	h := timed(t)
	units, program := h.Root+"/etc/systemd/system/", h.Root+"/usr/local/libexec/bootwright/bootwright"
	ok(t, h.KeepTimer(ctx, "lab", always(false)))
	if calls := asked(t, h); len(calls) != 0 {
		t.Fatal("nothing was there:", calls)
	}
	ok(t, h.KeepTimer(ctx, "lab", always(true)))
	if calls := asked(t, h); !slices.Equal(calls, []string{"daemon-reload", "enable --now bootwright-copies@lab.timer"}) {
		t.Fatal(calls)
	}
	if text(t, program) != "the first build" {
		t.Fatal(text(t, program))
	}
	for path, mode := range map[string]os.FileMode{program: 0o755, units + "bootwright-copies@.timer": 0o644, units + "bootwright-copies@.service": 0o644} {
		if info, err := os.Lstat(path); err != nil || info.Mode() != mode {
			t.Error(path, info, err)
		}
		if !strings.Contains(text(t, h.Root+"/restorecon.log"), path) {
			t.Error("without its label, systemd cannot use", path)
		}
	}
	ok(t, h.KeepTimer(ctx, "lab", always(true)))
	if calls := asked(t, h); len(calls) != 0 {
		t.Fatal("everything was there:", calls)
	}

	// A new build, while the old one still runs from the same place.
	old, err := os.Open(program)
	ok(t, err)
	defer old.Close()
	write(t, h.Root+"/home/op/bootwright", "the second build", 0o755)
	ok(t, h.KeepTimer(ctx, "lab", always(true)))
	was := make([]byte, 100)
	if n, _ := old.Read(was); string(was[:n]) != "the first build" || text(t, program) != "the second build" {
		t.Fatal("it writes into the running program:", string(was[:n]))
	}
	ok(t, h.KeepTimer(ctx, "other", always(true)))
	asked(t, h)

	// The fetch that the first build began ends only now. It must not bring its own files back.
	runs(t, h, program+" (deleted)")
	ok(t, h.KeepTimer(ctx, "lab", always(true)))
	if calls := asked(t, h); len(calls) != 0 || text(t, program) != "the second build" {
		t.Fatal(calls, text(t, program))
	}
	runs(t, h, h.Root+"/home/op/bootwright")

	// Somebody stopped one, and changed the unit.
	ok(t, os.Remove(h.Root+"/active/bootwright-copies@lab.timer"))
	write(t, units+"bootwright-copies@.timer", "[Timer]\n", 0o644)
	ok(t, h.KeepTimer(ctx, "lab", always(true)))
	if calls := asked(t, h); !slices.Equal(calls, []string{"daemon-reload", "enable --now bootwright-copies@lab.timer"}) || !strings.Contains(text(t, units+"bootwright-copies@.timer"), "OnUnitActiveSec=15min") {
		t.Fatal(calls)
	}

	// The shared files go with the last timer.
	ok(t, h.KeepTimer(ctx, "lab", always(false)))
	if calls := asked(t, h); !slices.Contains(calls, "disable --now bootwright-copies@lab.timer") || slices.Contains(calls, "daemon-reload") {
		t.Fatal(calls)
	}
	if text(t, program) != "the second build" {
		t.Fatal("the other context needs it")
	}
	ok(t, h.KeepTimer(ctx, "other", always(false)))
	if calls := asked(t, h); !slices.Contains(calls, "disable --now bootwright-copies@other.timer") || !slices.Contains(calls, "daemon-reload") {
		t.Fatal(calls)
	}
	if left, err := filepath.Glob(units + "*/*"); err != nil || len(left) != 0 {
		t.Fatal(left)
	}
	for _, path := range []string{filepath.Dir(program), units + "bootwright-copies@.timer", units + "bootwright-copies@.service"} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Error("it stays:", path, err)
		}
	}
}

// Proves: COPIES-6
func TestATimerThatCannotBeThereNamesTheCause(t *testing.T) {
	ctx := t.Context()
	h := timed(t)
	write(t, h.Root+"/broken", "", 0o600)
	e := wantCode(t, h.KeepTimer(ctx, "lab", always(true)), "copies.no-timer", "lab")
	if !strings.Contains(e.Message+strings.Join(e.Detail, "\n"), "Failed to connect to the bus") {
		t.Fatal(e, e.Detail)
	}
	ok(t, os.Remove(h.Root+"/broken"))
	ok(t, h.KeepTimer(ctx, "lab", always(true)))

	// systemd hangs.
	good := text(t, h.Root+"/usr/bin/systemctl")
	write(t, h.Root+"/usr/bin/systemctl", "#!/bin/sh\nexec sleep 60\n", 0o755)
	turn = 100 * time.Millisecond
	defer func() { turn = time.Minute }()
	wantCode(t, h.KeepTimer(ctx, "lab", always(false)), "copies.no-timer", "it does not end")
	turn = time.Minute
	write(t, h.Root+"/usr/bin/systemctl", good, 0o755)

	wantCode(t, h.KeepTimer(ctx, "lab", func() (bool, error) { return false, errors.New("a record cannot be read") }), "copies.no-timer", "a record cannot be read")
	if _, err := os.Lstat(h.Root + "/active/bootwright-copies@lab.timer"); err != nil {
		t.Fatal("nobody knows whether it is wanted, and it goes:", err)
	}

	// `systemd` starts the program as root, so nobody else may change it.
	ok(t, os.Chmod(h.Root+"/usr/local/libexec/bootwright", 0o777))
	e = wantCode(t, h.KeepTimer(ctx, "lab", always(true)), "copies.no-timer", "another account")
	if !strings.Contains(e.Next, "chmod go-w") {
		t.Fatal(e.Next)
	}

	// Another command makes or deletes a context, and hangs.
	release, err := (store.Store{Base: h.Base()}).Exclusive(ctx)
	ok(t, err)
	defer release()
	turn = 100 * time.Millisecond
	wantCode(t, h.KeepTimer(ctx, "lab", always(true)), "copies.no-timer", "another command")
}

// Proves: CONTROLLER-80, COPIES-6
func TestAnUninstallRemovesTheTimer(t *testing.T) {
	h := timed(t)
	ok(t, h.KeepTimer(t.Context(), "lab", always(true)))
	asked(t, h)
	folders, err := h.Leftovers()
	ok(t, err)
	for _, path := range []string{"/usr/local/libexec/bootwright", "/etc/systemd/system/bootwright-copies@.timer", "/etc/systemd/system/bootwright-copies@.service"} {
		if !slices.Contains(folders, h.Root+path) {
			t.Error("the question does not name", path, folders)
		}
	}
	// Somebody put a link in the place of the folder.
	program := h.Root + "/usr/local/libexec/bootwright"
	ok(t, os.Rename(program, h.Root+"/elsewhere"))
	ok(t, os.Symlink(h.Root+"/elsewhere", program))
	ok(t, h.Uninstall(t.Context()))
	if text(t, h.Root+"/elsewhere/bootwright") != "the first build" {
		t.Error("a link was followed")
	}
	if calls := asked(t, h); !slices.Contains(calls, "disable --now bootwright-copies@lab.timer") {
		t.Error(calls)
	}
	// A fetch that the timer had started ends only now.
	ok(t, h.KeepTimer(t.Context(), "lab", always(false)))
	if folders, err := h.Leftovers(); err != nil || folders != nil {
		t.Error(folders, err)
	}
}

// Without its unit, a fetch that waits for a server would go on, and end as a failed unit that nobody knows.
//
// Proves: COPIES-3, COPIES-6
func TestAFetchThatRunsEndsWithItsTimer(t *testing.T) {
	h := timed(t)
	ok(t, h.KeepTimer(t.Context(), "lab", always(true)))
	asked(t, h)
	ok(t, h.KeepTimer(t.Context(), "lab", always(false)))
	if calls := asked(t, h); !slices.Equal(calls, []string{"disable --now bootwright-copies@lab.timer", "stop bootwright-copies@lab.service", "daemon-reload"}) {
		t.Fatal(calls)
	}

	// The fetch itself found that nobody wants it any more. Its end is near, and it cannot wait for that.
	ok(t, h.KeepTimer(t.Context(), "lab", always(true)))
	asked(t, h)
	runs(t, h, h.Root+"/usr/local/libexec/bootwright/bootwright")
	ok(t, h.KeepTimer(t.Context(), "lab", always(false)))
	if calls := asked(t, h); slices.Contains(calls, "stop bootwright-copies@lab.service") || !slices.Contains(calls, "daemon-reload") {
		t.Fatal(calls)
	}
}

// Who stops a fetch has the lock that the fetch would wait for. But what has begun comes to its end.
//
// Proves: COPIES-3, COPIES-6
func TestAnInterruptEndsOnlyTheWait(t *testing.T) {
	h := timed(t)
	release, err := (store.Store{Base: h.Base()}).Exclusive(t.Context())
	ok(t, err)
	ctx, interrupt := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, interrupt)
	begun := time.Now()
	wantCode(t, h.KeepTimer(ctx, "lab", always(true)), "copies.no-timer", "lab")
	if took := time.Since(begun); took > 10*time.Second {
		t.Error("it waits on:", took)
	}
	release()

	ctx, interrupt = context.WithCancel(t.Context())
	ok(t, h.KeepTimer(ctx, "lab", func() (bool, error) { interrupt(); return true, nil }))
	if calls := asked(t, h); !slices.Equal(calls, []string{"daemon-reload", "enable --now bootwright-copies@lab.timer"}) {
		t.Fatal(calls)
	}
}

// The real systemd accepts the units.
//
// Proves: COPIES-1
func TestTheUnitsAreRight(t *testing.T) {
	analyze, err := exec.LookPath("systemd-analyze")
	if err != nil {
		t.Skip("this host has no systemd-analyze")
	}
	h := timed(t)
	ok(t, h.KeepTimer(t.Context(), "my-lab", always(true)))
	ok(t, os.RemoveAll(h.Root+"/etc/systemd/system/timers.target.wants"))
	for _, name := range []string{"sysinit", "basic", "timers", "shutdown", "time-set", "time-sync"} {
		write(t, h.Root+"/usr/lib/systemd/system/"+name+".target", "[Unit]\nDescription=Another unit\n", 0o644)
	}
	out, err := exec.Command(analyze, "verify", "--man=no", "--root="+h.Root, "bootwright-copies@my-lab.timer", "bootwright-copies@my-lab.service").CombinedOutput()
	if err != nil || len(out) != 0 {
		t.Fatalf("%v\n%s", err, out)
	}
	service := text(t, h.Root+"/etc/systemd/system/bootwright-copies@.service")
	if !strings.Contains(service, "\nExecStart=/usr/local/libexec/bootwright/bootwright context fetch --context %i\n") {
		t.Fatal(service)
	}
	// A timer that a command could not remove goes with its next fetch. This one fails, because the context is gone.
	if !strings.Contains(service, "\nCollectMode=inactive-or-failed\n\n[Service]\n") {
		t.Fatal("a failed unit stays without its timer:", service)
	}
	if unit := text(t, h.Root+"/etc/systemd/system/bootwright-copies@.timer"); !strings.Contains(unit, "\nWantedBy=timers.target\n") {
		t.Fatal("it does not start with the host, and KeepTimer looks for its link there:", unit)
	}
}
