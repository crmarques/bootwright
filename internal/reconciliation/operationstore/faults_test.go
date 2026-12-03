package operationstore

import (
	"context"
	"errors"
	"os"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// A write to either area that meets an errno returns an error that is both a
// RecordFault and the errno itself, so the engine can name the stores' fault
// and never blame them for a capability's.
func TestAStoreWriteErrorUnwrapsToTheRecordFaultAndItsErrno(t *testing.T) {
	ctx := context.Background()
	writes := map[string]func(Area) error{
		"EnsureDirectory": func(a Area) error { return a.EnsureDirectory(ctx, "alpha") },
		"WriteExclusive":  func(a Area) error { return a.WriteExclusive(ctx, "alpha/record", []byte("{}")) },
		"Replace":         func(a Area) error { return a.Replace(ctx, "alpha/record", []byte("{}"), nil) },
		"Append":          func(a Area) error { return a.Append(ctx, "alpha/log", []byte("{}")) },
		"RemoveDirectory": func(a Area) error { return a.RemoveDirectory(ctx, "alpha") },
		"RemoveRecord":    func(a Area) error { return a.RemoveRecord(ctx, "alpha/record", []byte("{}")) },
		"Sync":            func(a Area) error { return a.Sync(ctx, "alpha") },
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			records, logs := newArea(), emptyArea()
			full := &os.PathError{Op: "write", Path: "/private", Err: syscall.ENOSPC}
			for _, key := range []string{"ensure", "write", "replace", "append", "remove", "unlink", "sync"} {
				records.fail[key], logs.fail[key] = full, full
			}
			store := New(records, logs, fixedClock())
			for _, area := range []Area{store.area, store.logs} {
				err := write(area)
				var fault *RecordFault
				if !errors.As(err, &fault) || !errors.Is(err, syscall.ENOSPC) {
					t.Fatalf("%s returned %v, want a RecordFault over ENOSPC", name, err)
				}
			}
		})
	}
}

// A typed failure keeps its own shape, and a store over a wrapped area does not
// wrap it again; the log area's retention is covered by
// TestRegistrationRetainsTheLogsOfTheCurrentOperations.
func TestTheRecordFaultLeavesTypedFailuresAlone(t *testing.T) {
	ctx := context.Background()
	typed := diagnostics.NewFailure("test.refused", "refused", "")
	records := newArea()
	records.fail["write"] = typed
	store := New(records, records.logs, fixedClock())
	if err := store.area.WriteExclusive(ctx, "alpha/record", []byte("{}")); err != typed {
		t.Fatalf("a typed failure was wrapped: %v", err)
	}
	if again := New(store.area, store.logs, fixedClock()); again.area != store.area {
		t.Fatal("a store over a wrapped area wrapped it again")
	}
}
