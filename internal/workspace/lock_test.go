package workspace

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Proves: SAFETY-5, SAFETY-33
func TestBusyLockNamesHolder(t *testing.T) {
	id := "op-" + strings.Repeat("a", 32)
	store := Store{Root: t.TempDir(), Account: "tester", Command: "apply"}
	c, err := store.Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	held, err := c.OperationLock()
	if err != nil {
		t.Fatal(err)
	}
	c.NoteOperation(id)
	record, err := c.readHolder()
	if err != nil || record.PID != os.Getpid() || record.Command != "apply" || record.Operation != id || time.Since(record.Started) > time.Minute {
		t.Fatal(record, err)
	}
	for name, take := range map[string]func() (func(), error){"exclusive": c.Hold, "shared": c.Inspect} {
		_, err = take()
		var busy *BusyError
		if !errors.Is(err, syscall.EWOULDBLOCK) || !errors.As(err, &busy) || busy.Stale {
			t.Fatal(name, err)
		}
		for _, want := range []string{"safety.object-busy:", "bootwright apply", id, "since " + record.Started.UTC().Format(time.RFC3339), "operation show --id " + id} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("%s: %q lacks %q", name, err, want)
			}
		}
	}
	if !c.Running() {
		t.Fatal("running lock not reported")
	}
	err = ContextBusy(func() error { _, err := c.Inspect(); return err }())
	if err == nil || !strings.HasPrefix(err.Error(), "safety.context-busy:") {
		t.Fatal(err)
	}
	held.Close()
	release, err := c.Hold()
	if err != nil {
		t.Fatal(err)
	}
	release()
}

// Proves: SAFETY-33, SAFETY-37
func TestBusyLockReportsStaleHolder(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "tester", Command: "machine power stop"}).Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	held, err := c.OperationLock()
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	gone := os.Getpid() + 1
	for syscall.Kill(gone, 0) != syscall.ESRCH {
		gone++
	}
	c.writeHolder(Holder{PID: gone, Command: "machine power stop", Started: time.Now().UTC()})
	_, err = c.Hold()
	var busy *BusyError
	if !errors.As(err, &busy) || !busy.Stale || !strings.Contains(err.Error(), "is not running") || !strings.Contains(err.Error(), "does not break") {
		t.Fatal(err)
	}
	if !c.Running() {
		t.Fatal("stale holder lost the lock")
	}
	if err = os.WriteFile(c.holderPath(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Hold(); err == nil || !strings.HasPrefix(err.Error(), "safety.object-busy:") || !strings.Contains(err.Error(), "another command holds") {
		t.Fatal(err)
	}
	held.Close()
	release, err := c.Hold()
	if err != nil {
		t.Fatal("the hold outlived its last holder:", err)
	}
	release()
}
