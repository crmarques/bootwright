//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"
)

func durableDirectoryParent(t *testing.T) *directory {
	t.Helper()
	path := filepath.Join(t.TempDir(), "parent")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	file, err := kernel.WalkAbsolute(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	stat, err := kernel.StatHandle(file)
	if err != nil {
		file.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return &directory{File: file, Path: path, Identity: stat}
}

type directoryCreator struct {
	name   string
	ensure func(ctx context.Context, store *Store, parent *directory, name string) (*directory, error)
}

func directoryCreators() []directoryCreator {
	return []directoryCreator{
		{name: "ensureDirectory", ensure: func(ctx context.Context, store *Store, parent *directory, name string) (*directory, error) {
			return store.ensureDirectory(ctx, parent, name)
		}},
		{name: "operationArea.child", ensure: func(ctx context.Context, store *Store, parent *directory, name string) (*directory, error) {
			return (&operationArea{store: store, logged: true}).child(ctx, parent, name, true)
		}},
	}
}

// Every path that returns a child to a writer syncs the parent first: the
// child it created, one it found already there, and one another writer
// created between its open and its mkdir.
func TestEveryDirectoryEnsureSyncsTheParentBeforeReturningTheChild(t *testing.T) {
	t.Parallel()
	for _, creator := range directoryCreators() {
		for _, path := range []string{"created", "opened", "concurrently created"} {
			t.Run(creator.name+"/"+path, func(t *testing.T) {
				t.Parallel()
				parent := durableDirectoryParent(t)
				if path == "opened" {
					if err := os.Mkdir(filepath.Join(parent.Path, "child"), 0700); err != nil {
						t.Fatal(err)
					}
				}
				fired := false
				trace := []string{}
				store := New(Options{})
				store.fail = func(point string) error {
					trace = append(trace, point)
					if path == "concurrently created" && point == string(checkpointMkdir) && !fired {
						fired = true
						return os.Mkdir(filepath.Join(parent.Path, "child"), 0700)
					}
					return nil
				}
				child, err := creator.ensure(context.Background(), store, parent, "child")
				if err != nil {
					t.Fatal(err)
				}
				defer child.File.Close()
				if path == "concurrently created" && !fired {
					t.Fatal("the concurrent creation was never injected")
				}
				last := len(trace) - 1
				if last < 0 || trace[last] != string(checkpointSyncDirectory) {
					t.Fatalf("%s child returned without a final parent sync; trace %v", path, trace)
				}
			})
		}
	}
}

// A writer that opens a directory between another writer's mkdir and that
// writer's parent sync proceeds only after syncing the parent itself.
func TestASecondWriterBetweenAMkdirAndItsSyncSyncsTheParent(t *testing.T) {
	t.Parallel()
	for _, creator := range directoryCreators() {
		t.Run(creator.name, func(t *testing.T) {
			t.Parallel()
			parent := durableDirectoryParent(t)
			second := []string{}
			secondStore := New(Options{})
			secondStore.fail = func(point string) error {
				second = append(second, point)
				return nil
			}
			fired := false
			first := New(Options{})
			first.fail = func(point string) error {
				if point != string(checkpointSyncDirectory) || fired {
					return nil
				}
				fired = true
				child, err := creator.ensure(context.Background(), secondStore, parent, "child")
				if err != nil {
					return err
				}
				child.File.Close()
				return nil
			}
			child, err := creator.ensure(context.Background(), first, parent, "child")
			if err != nil {
				t.Fatal(err)
			}
			child.File.Close()
			if !fired {
				t.Fatal("the second writer was never injected between the mkdir and its sync")
			}
			if slices.Contains(second, string(checkpointMkdir)) {
				t.Fatalf("the second writer created the directory again; trace %v", second)
			}
			if !slices.Equal(second, []string{string(checkpointSyncDirectory)}) {
				t.Fatalf("the second writer proceeded without syncing the parent; trace %v", second)
			}
		})
	}
}

// A read never syncs, creates or repairs a directory.
func TestAnOperationAreaReadOpensWithoutSyncing(t *testing.T) {
	t.Parallel()
	parent := durableDirectoryParent(t)
	if err := os.Mkdir(filepath.Join(parent.Path, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	trace := []string{}
	store := New(Options{})
	store.fail = func(point string) error {
		trace = append(trace, point)
		return nil
	}
	area := &operationArea{store: store, logged: true}
	child, err := area.child(context.Background(), parent, "child", false)
	if err != nil {
		t.Fatal(err)
	}
	child.File.Close()
	if _, err := area.child(context.Background(), parent, "absent", false); !errors.Is(err, syscall.ENOENT) {
		t.Fatalf("read of an absent directory: %v", err)
	}
	if len(trace) != 0 {
		t.Fatalf("a read reached durable effects %v", trace)
	}
}
