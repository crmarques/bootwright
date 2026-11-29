package contextfs

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// A refusal names a lifecycle operation entry relative to the state root, as
// every store refusal does, so it reads the same whatever the root's location
// on the host.
func TestALifecycleOperationEntryRefusalNamesItsStoreRelativePath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := lifecycleFixture(t)
	if err := syscall.Mkfifo(filepath.Join(operationsRoot(t, store, "example"), "op-1"), 0600); err != nil {
		t.Fatal(err)
	}
	err := store.ReadLifecycle(ctx, "example", func(view lifecycle.View) error {
		_, _, err := view.Operations().Read(ctx, "op-1/state.json", 1024)
		return err
	})
	reported := diagnostics.Of(err)
	const want = "lifecycle operation entry is not this store's own: contexts/example/state/operations/op-1"
	if len(reported) != 1 || reported[0].Code != "context.state" || !strings.HasPrefix(reported[0].Message, want) || strings.Contains(reported[0].Message, store.options.Root) {
		t.Fatalf("the refusal does not name its store-relative entry: %v %#v", err, reported)
	}
}

func TestOperationListingRefusesForeignEntries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := lifecycleFixture(t)
	root := operationsRoot(t, store, "example")
	writePrivate(t, filepath.Join(root, "held.json"), []byte("{}\n"))
	foreignDirectory := func(path string) error {
		if err := os.Mkdir(path, 0700); err != nil {
			return err
		}
		return os.Chmod(path, 0755)
	}
	for _, test := range []struct {
		name, entry, target string
		prepare             func(string) error
		reason              string
	}{
		{"unsafe name", "Not-an-operation", "", func(path string) error { return os.Mkdir(path, 0700) }, "its name is not one this area creates"},
		{"foreign directory", "op-foreign", "op-foreign", foreignDirectory, "permissions"},
		{"special file", "op-pipe", "", func(path string) error { return syscall.Mkfifo(path, 0600) }, "neither a regular file nor a directory"},
	} {
		t.Run(test.name, func(t *testing.T) {
			entry := filepath.Join(root, test.entry)
			if err := test.prepare(entry); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Remove(entry); err != nil {
					t.Error(err)
				}
			})
			err := store.ReadLifecycle(ctx, "example", func(view lifecycle.View) error {
				entries, err := view.Operations().Entries(ctx, test.target)
				if len(entries) != 0 {
					t.Errorf("the refusal returned a partial listing: %+v", entries)
				}
				return err
			})
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "context.state" ||
				!strings.Contains(reported[0].Message, "contexts/example/state/operations/"+test.entry) ||
				!strings.Contains(reported[0].Message, test.reason) {
				t.Fatalf("listing refusal = %+v (%v)", reported, err)
			}
		})
	}
}

func TestOperationInspectionRefusesPathsAndStorageBeyondTheDepthLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := lifecycleFixture(t)
	path := strings.Repeat("nested/", maxOperationSegments) + "deep"
	root := operationsRoot(t, store, "example")
	if err := os.MkdirAll(filepath.Join(root, path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := store.ReadLifecycle(ctx, "example", func(view lifecycle.View) error {
		area := view.Operations()
		entries, err := area.Entries(ctx, path)
		if len(entries) != 0 {
			t.Fatalf("over-depth listing returned %d entries", len(entries))
		}
		expectRefusal(t, err, "lifecycle operation path exceeds its depth bounds")
		count, size, err := area.Usage(ctx)
		if count != 0 || size != 0 {
			t.Fatalf("over-depth storage had a partial measurement of %d entries and %d bytes", count, size)
		}
		expectRefusal(t, err, "lifecycle operation storage exceeds its depth bound")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Deciding whether a root without a registry is empty lists it through a
// fresh handle, so the held root handle keeps its directory offset for every
// later listing through it.
func TestReadingTheRegistryLeavesTheHeldRootListingAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := fixture(t)
	if err := os.Mkdir(store.options.Root, 0700); err != nil {
		t.Fatal(err)
	}
	const stage = "pending-0123456789abcdef0123456789abcdef.json"
	if err := os.WriteFile(filepath.Join(store.options.Root, stage), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := store.openRoot(ctx, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer root.File.Close()
	if _, exists, err := readRegistry(ctx, root); exists || err == nil {
		t.Fatalf("a root holding only a foreign stage read as a registry: exists=%v err=%v", exists, err)
	}
	names, err := root.File.Readdirnames(-1)
	if err != nil || !slices.Equal(names, []string{stage}) {
		t.Fatalf("the held root handle lists %v (%v), want only %s", names, err, stage)
	}
}
