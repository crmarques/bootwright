//go:build linux && amd64

package contextfs

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

const (
	holderRootVariable = "BOOTWRIGHT_TEST_HOLDER_ROOT"
	holderHeldMarker   = "holder-helper-held"
)

// as is another Store on the same root that names command as its own.
func as(store *Store, command string) *Store {
	options := store.options
	options.Command = command
	return New(options)
}

// holding runs take on another goroutine until it calls back, keeps it there
// until the returned release, and fails the test if it ended first.
func holding(t *testing.T, take func(held func()) error) func() {
	t.Helper()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- take(func() {
			close(entered)
			<-release
		})
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("the holder never took its lock: %+v", diagnostics.Of(err))
	}
	return sync.OnceFunc(func() {
		close(release)
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func holdLease(t *testing.T, store *Store) func() {
	return holding(t, func(held func()) error {
		return store.MutateLifecycle(context.Background(), "example", func(lifecycle.Transaction) error { held(); return nil })
	})
}

func holdBounded(t *testing.T, store *Store) func() {
	return holding(t, func(held func()) error {
		return store.RunLifecycle(context.Background(), "example", func(lifecycle.RunView) error { held(); return nil })
	})
}

func busyMessage(t *testing.T, err error) string {
	t.Helper()
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "context.busy" {
		t.Fatalf("the refusal = %#v, want one context.busy", reported)
	}
	return reported[0].Message
}

func mutate(store *Store) error {
	return store.MutateLifecycle(context.Background(), "example", func(lifecycle.Transaction) error { return nil })
}

func heldText(command string, pid int) string {
	return "bootwright " + command + " (pid " + strconv.Itoa(pid) + ", since "
}

// A loser's context.busy names each verified holder of the lock it met: an
// exclusive lease, both shared bounded-run holders, or the root lock's
// exclusive holder past the root lock wait.
func TestABusyRefusalNamesItsHolder(t *testing.T) {
	t.Parallel()
	pid := os.Getpid()
	t.Run("an exclusive lease", func(t *testing.T) {
		t.Parallel()
		store := rootWaitFixture(t)
		release := holdLease(t, as(store, "apply"))
		defer release()
		if message := busyMessage(t, mutate(as(store, "destroy"))); !strings.Contains(message, "held by "+heldText("apply", pid)) {
			t.Fatalf("the refusal %q does not name the apply holding the lease", message)
		}
	})
	t.Run("two shared bounded runs", func(t *testing.T) {
		t.Parallel()
		store := rootWaitFixture(t)
		first := holdBounded(t, as(store, "diff"))
		defer first()
		second := holdBounded(t, as(store, "machine power"))
		defer second()
		message := busyMessage(t, mutate(as(store, "apply")))
		if !strings.Contains(message, heldText("diff", pid)) || !strings.Contains(message, heldText("machine power", pid)) || !strings.Contains(message, ") and bootwright ") {
			t.Fatalf("the refusal %q does not name both bounded runs", message)
		}
	})
	t.Run("the root lock past its wait", func(t *testing.T) {
		t.Parallel()
		store := rootWaitFixture(t)
		release := holding(t, func(held func()) error {
			return as(store, "context update").Transact(context.Background(), false, nil, func(contexts.Transaction) error { held(); return nil })
		})
		defer release()
		loser := as(store, "apply")
		loser.rootWait = rootHold
		if message := busyMessage(t, mutate(loser)); !strings.Contains(message, "held by "+heldText("context update", pid)) {
			t.Fatalf("the refusal %q does not name the root lock's holder", message)
		}
	})
}

// A holder record is advisory: with it deleted the lease still excludes, and
// the refusal says the holder is unknown.
func TestTheHolderRecordIsNeverTheLock(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	release := holdLease(t, as(store, "apply"))
	defer release()
	records, err := filepath.Glob(filepath.Join(store.holdersPath(), "*.json"))
	if err != nil || len(records) == 0 {
		t.Fatalf("the holder wrote no record: %v %v", records, err)
	}
	for _, record := range records {
		if err := os.Remove(record); err != nil {
			t.Fatal(err)
		}
	}
	if message := busyMessage(t, mutate(as(store, "destroy"))); !strings.Contains(message, "holder unknown") {
		t.Fatalf("the refusal %q names a holder no record names", message)
	}
}

// A holder root that is a link, or is not private, is neither written nor
// read, and the command it would have named succeeds.
func TestAHolderRecordThatCannotBeWrittenRefusesNothing(t *testing.T) {
	t.Parallel()
	for name, plant := range map[string]func(t *testing.T, path, elsewhere string){
		"a link": func(t *testing.T, path, elsewhere string) {
			if err := os.Symlink(elsewhere, path); err != nil {
				t.Fatal(err)
			}
		},
		"open to others": func(t *testing.T, path, _ string) {
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0755); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := rootWaitFixture(t)
			elsewhere := t.TempDir()
			if err := os.RemoveAll(store.holdersPath()); err != nil {
				t.Fatal(err)
			}
			plant(t, store.holdersPath(), elsewhere)
			if err := mutate(as(store, "apply")); err != nil {
				t.Fatalf("the command refused over an unwritable holder root: %+v", diagnostics.Of(err))
			}
			for _, dir := range []string{elsewhere, store.holdersPath()} {
				if entries, _ := os.ReadDir(dir); len(entries) != 0 {
					t.Fatalf("%s holds %d entries", dir, len(entries))
				}
			}
			release := holdLease(t, as(store, "apply"))
			defer release()
			if message := busyMessage(t, mutate(as(store, "destroy"))); !strings.Contains(message, "holder unknown") {
				t.Fatalf("the refusal %q read a holder from an unsafe root", message)
			}
		})
	}
}

// plantHolder writes a record in the holder root and holds its lock, as a
// live holder does, and returns the release.
func plantHolder(t *testing.T, store *Store, name string, record holderRecord) func() {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.holdersPath(), name)
	if err := os.MkdirAll(store.holdersPath(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return func() { file.Close() }
}

// A record whose process is gone or another one, of another boot, or whose
// lock nobody holds names no holder, and the next writer's sweep removes a
// record whose lock is free.
func TestAKilledHoldersRecordIsNeitherShownNorKept(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	root, err := store.openRoot(context.Background(), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer root.File.Close()
	_, start, err := processStat("self")
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootID()
	if err != nil {
		t.Fatal(err)
	}
	live := holderRecord{Lock: holderRootLock, Mode: holderExclusive, Directory: root.Identity.Ino, Command: "apply", PID: os.Getpid(), Start: start, Boot: boot, Acquired: time.Now().UTC().Format(time.RFC3339)}
	reused, otherBoot := live, live
	reused.Command, reused.Start = "destroy", start+1
	otherBoot.Command, otherBoot.Boot = "diff", "00000000-0000-0000-0000-000000000000"
	defer plantHolder(t, store, "1-1-1.json", reused)()
	defer plantHolder(t, store, "1-1-2.json", otherBoot)()
	if held := store.rootHolder(root); held != "held by a read command or an unrecorded holder" {
		t.Fatalf("a reused pid or another boot's record was shown: %q", held)
	}
	shown := plantHolder(t, store, "1-1-3.json", live)
	if held := store.rootHolder(root); !strings.Contains(held, heldText("apply", os.Getpid())) {
		shown()
		t.Fatalf("a live record was not shown: %q", held)
	}
	shown()
	if held := store.rootHolder(root); strings.Contains(held, "apply") {
		t.Fatalf("a record whose lock is free was shown: %q", held)
	}
	if err := mutate(as(store, "apply")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store.holdersPath(), "1-1-3.json")); !os.IsNotExist(err) {
		t.Fatalf("the next writer kept a record whose lock is free: %v", err)
	}
	for _, kept := range []string{"1-1-1.json", "1-1-2.json"} {
		if _, err := os.Stat(filepath.Join(store.holdersPath(), kept)); err != nil {
			t.Fatalf("the sweep removed %s, whose lock is held: %v", kept, err)
		}
	}
}

// A stage a killed writer left is swept like a free record, and stages never
// count toward the bound on the records a reader lists: past 1024 stale stages
// the live record is still listed.
func TestAStaleHolderStageIsSweptAndNeverHidesAHolder(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	if err := os.MkdirAll(store.holdersPath(), 0700); err != nil {
		t.Fatal(err)
	}
	for index := range maxHolderEntries + 1 {
		if err := os.WriteFile(filepath.Join(store.holdersPath(), "0-0-"+strconv.Itoa(index)+holderStageSuffix), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	defer plantHolder(t, store, "1-1-1.json", holderRecord{Lock: holderRootLock})()
	dir, err := store.openHolders(false)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.File.Close()
	if names := kernel.HolderNames(dir, maxHolderEntries, holderRecordSuffix); !slices.Equal(names, []string{"1-1-1.json"}) {
		t.Fatalf("past %d stale stages the reader listed %v", maxHolderEntries, names)
	}
	if err := mutate(as(store, "apply")); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(store.holdersPath())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "1-1-1.json" {
		t.Fatalf("the writer's sweep left %d entries, want only the held record", len(entries))
	}
}

// TestHolderHelper is the child TestAStoppedHolderIsShownStopped and
// TestAKilledHolderLeavesNoHolder run: it holds the lease of the parent's
// context as an apply until it is stopped or killed.
func TestHolderHelper(t *testing.T) {
	root := os.Getenv(holderRootVariable)
	if root == "" {
		t.Skip("subprocess helper for the holder tests")
	}
	options := testOptions(root)
	options.Command = "apply"
	err := New(options).MutateLifecycle(context.Background(), "example", func(lifecycle.Transaction) error {
		os.Stdout.WriteString(holderHeldMarker + "\n")
		select {}
	})
	t.Fatalf("the helper's lease ended: %v", err)
}

func startHolder(t *testing.T, store *Store) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "-test.run=^TestHolderHelper$")
	command.Env = append(os.Environ(), holderRootVariable+"="+store.options.Root)
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		command.Process.Signal(syscall.SIGCONT)
		command.Process.Kill()
		command.Wait()
	})
	lines := bufio.NewScanner(output)
	for lines.Scan() {
		if lines.Text() == holderHeldMarker {
			return command
		}
	}
	t.Fatal("the holder helper never took its lease")
	return nil
}

// A holder a job-control stop suspended is named stopped, with the way to
// let the kernel free its lock.
func TestAStoppedHolderIsShownStopped(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	holder := startHolder(t, store)
	if err := holder.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	pid := holder.Process.Pid
	deadline := time.Now().Add(5 * time.Second)
	for {
		if state, _, err := processStat(strconv.Itoa(pid)); err == nil && (state == "T" || state == "t") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the holder never stopped")
		}
		time.Sleep(10 * time.Millisecond)
	}
	message := busyMessage(t, mutate(as(store, "destroy")))
	if !strings.Contains(message, heldText("apply", pid)) || !strings.Contains(message, "process stopped: resume it with kill -CONT "+strconv.Itoa(pid)) {
		t.Fatalf("the refusal %q does not name the stopped holder", message)
	}
}

// A killed holder's lease is free and its record, left behind, names no one;
// the next writer removes it.
func TestAKilledHolderLeavesNoHolder(t *testing.T) {
	t.Parallel()
	store := rootWaitFixture(t)
	holder := startHolder(t, store)
	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	holder.Wait()
	left, err := filepath.Glob(filepath.Join(store.holdersPath(), strconv.Itoa(holder.Process.Pid)+"-*.json"))
	if err != nil || len(left) != 1 {
		t.Fatalf("the killed holder left %v (%v), want its one record", left, err)
	}
	if err := mutate(as(store, "apply")); err != nil {
		t.Fatalf("the lease of a killed holder was not free: %+v", diagnostics.Of(err))
	}
	if _, err := os.Stat(left[0]); !os.IsNotExist(err) {
		t.Fatalf("the next writer kept the killed holder's record: %v", err)
	}
}
