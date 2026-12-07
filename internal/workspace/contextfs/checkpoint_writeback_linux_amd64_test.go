//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// writeBack models one allowed power-loss outcome: every unsynchronized
// write is lost. Directory entries refer to inodes, so syncing a name
// persists neither a child's contents nor the entries in a child directory.
type writeBack struct {
	t      *testing.T
	parent string
	root   uint64
	nodes  map[uint64]*writeBackNode
}

type writeBackNode struct {
	dir   bool
	names map[string]uint64
	data  []byte
}

func newOperationWriteBack(t *testing.T, store *Store) *writeBack {
	t.Helper()
	parent := filepath.Join(store.options.Root, "contexts", checkpointContext, "state")
	image := &writeBack{t: t, parent: parent, nodes: map[uint64]*writeBackNode{}}
	image.root = image.capture(parent, true)
	return image
}

func (w *writeBack) capture(path string, seed bool) uint64 {
	w.t.Helper()
	file, err := os.Open(path)
	if err != nil {
		w.t.Fatal(err)
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		w.t.Fatal(err)
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		file.Close()
		w.t.Fatalf("unexpected file type in operation replay at %s", path)
	}
	inode := info.Sys().(*syscall.Stat_t).Ino
	node := w.nodes[inode]
	if node == nil {
		// Keep the inode allocated even after an unlink, so no later staging
		// file can reuse its identity and inherit its durable bytes.
		node = &writeBackNode{dir: info.IsDir()}
		w.nodes[inode] = node
		w.t.Cleanup(func() { _ = file.Close() })
	} else {
		file.Close()
	}
	if !info.IsDir() {
		if seed {
			node.data, err = os.ReadFile(path)
			if err != nil {
				w.t.Fatal(err)
			}
		}
		return inode
	}
	if seed {
		w.captureNames(path, node, true)
	}
	return inode
}

func (w *writeBack) captureNames(path string, node *writeBackNode, seed bool) {
	w.t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil {
		w.t.Fatal(err)
	}
	node.names = make(map[string]uint64, len(entries))
	for _, entry := range entries {
		if path != w.parent || entry.Name() == "operations" {
			node.names[entry.Name()] = w.capture(filepath.Join(path, entry.Name()), seed)
		}
	}
}

func (w *writeBack) sync(path string) {
	w.t.Helper()
	top := filepath.Join(w.parent, "operations")
	if path != w.parent && path != top && !filepath.IsLocal(relativeTo(top, path)) {
		return
	}
	inode := w.capture(path, false)
	node := w.nodes[inode]
	if node.dir {
		w.captureNames(path, node, false)
		return
	}
	var err error
	node.data, err = os.ReadFile(path)
	if err != nil {
		w.t.Fatal(err)
	}
}

func relativeTo(top, path string) string {
	relative, err := filepath.Rel(top, path)
	if err != nil {
		return ""
	}
	return relative
}

func (w *writeBack) replay(t *testing.T) {
	t.Helper()
	target := filepath.Join(w.parent, "operations")
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	if inode := w.nodes[w.root].names["operations"]; inode != 0 {
		w.restore(t, target, inode)
	}
}

func (w *writeBack) restore(t *testing.T, path string, inode uint64) {
	t.Helper()
	node := w.nodes[inode]
	if !node.dir {
		if err := os.WriteFile(path, node.data, 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	for name, child := range node.names {
		w.restore(t, filepath.Join(path, name), child)
	}
}

func TestOperationPublicationsSurviveWriteBackReplay(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		scenario checkpointScenario
		name     string
		old, new []byte
	}{
		{checkpointOperationExclusiveScenario(), "index.json", nil, checkpointFirstRecord},
		{checkpointOperationReplaceScenario(), "index.json", checkpointFirstRecord, checkpointLargeRecord},
		{checkpointOperationAppendScenario(), "log.jsonl", nil, checkpointLogLine},
		{checkpointOperationPruneScenario(), checkpointPrunePrevious, checkpointFirstRecord, nil},
	} {
		t.Run(test.scenario.name, func(t *testing.T) {
			t.Parallel()
			trace := checkpointTrace(t, test.scenario)
			ctx := t.Context()
			for index, point := range trace {
				t.Run(fmt.Sprintf("%s/%03d-%s", checkpointPowerLoss, index, point), func(t *testing.T) {
					store := test.scenario.prepare(t)
					checkpointInterrupt(t, test.scenario, store, trace, index, checkpointPowerLoss, "")
					data, err := os.ReadFile(filepath.Join(store.options.Root, "contexts", checkpointContext, "state", "operations", test.name))
					if errors.Is(err, os.ErrNotExist) {
						if test.old != nil && test.new != nil {
							t.Fatal("the previously durable record disappeared")
						}
						if test.scenario.name == "operation-prune" {
							if err := checkpointOperationHolds(ctx, store, checkpointPruneCurrent, checkpointFirstRecord); err != nil {
								t.Fatalf("pruning lost the previous record before its replacement was durable: %v", err)
							}
						}
					} else if err != nil || !(test.old != nil && bytes.Equal(data, test.old) || test.new != nil && bytes.Equal(data, test.new)) {
						t.Fatalf("replayed record has %d bytes outside its old or new value (%v)", len(data), err)
					}
					if failure := checkpointConverges(t, ctx, test.scenario, store, checkpointPowerLoss); failure != nil {
						t.Fatal(failure)
					}
				})
			}
			t.Run("after-success", func(t *testing.T) {
				store := test.scenario.prepare(t)
				image := newOperationWriteBack(t, store)
				store.synced = image.sync
				if err := test.scenario.operate(t, ctx, store); err != nil {
					t.Fatal(err)
				}
				store.synced = nil
				image.replay(t)
				if err := test.scenario.settled(t, ctx, store); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

const checkpointPrunePrevious = "prior/old.json"
const checkpointPruneCurrent = "retained/current.json"

func checkpointOperationPruneScenario() checkpointScenario {
	operate := func(_ *testing.T, ctx context.Context, store *Store) error {
		return checkpointMutateLifecycle(ctx, store, func(tx lifecycle.Transaction) error {
			area := tx.Operations()
			if err := area.EnsureDirectory(ctx, "retained"); err != nil {
				return err
			}
			if _, found, err := area.Read(ctx, checkpointPruneCurrent, maxOperationRecord); err != nil {
				return err
			} else if !found {
				if err := area.WriteExclusive(ctx, checkpointPruneCurrent, checkpointFirstRecord); err != nil {
					return err
				}
			}
			if err := area.RemoveRecord(ctx, checkpointPrunePrevious, checkpointFirstRecord); err != nil {
				return err
			}
			return area.RemoveDirectory(ctx, "prior")
		})
	}
	return checkpointLifecycleScenario(checkpointScenario{
		name: "operation-prune",
		prepare: func(t *testing.T) *Store {
			store := checkpointPublishedFixture(t)
			ctx := t.Context()
			if err := checkpointMutateLifecycle(ctx, store, func(tx lifecycle.Transaction) error {
				return tx.Operations().WriteExclusive(ctx, checkpointPrunePrevious, checkpointFirstRecord)
			}); err != nil {
				t.Fatal(err)
			}
			return store
		},
		operate: operate,
		retry:   operate,
		settled: func(_ *testing.T, ctx context.Context, store *Store) error {
			if err := checkpointOperationHolds(ctx, store, checkpointPruneCurrent, checkpointFirstRecord); err != nil {
				return err
			}
			return store.ReadLifecycle(ctx, checkpointContext, func(view lifecycle.View) error {
				entries, err := view.Operations().Entries(ctx, "")
				if err != nil {
					return err
				}
				if len(entries) != 1 || entries[0].Name != "retained" {
					return fmt.Errorf("superseded operation records remain after pruning: %v", entries)
				}
				return nil
			})
		},
	})
}

func TestRemovalRetryMakesObservedAbsenceDurable(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	removeRecord := func(area operationstore.Area) error {
		return area.RemoveRecord(ctx, checkpointPrunePrevious, checkpointFirstRecord)
	}
	removeDirectory := func(area operationstore.Area) error {
		return area.RemoveDirectory(ctx, "prior")
	}
	for _, test := range []struct {
		name    string
		prepare func(operationstore.Area) error
		remove  func(operationstore.Area) error
		retry   func(operationstore.Area) error
		absent  string
	}{
		{"record", func(area operationstore.Area) error {
			return area.WriteExclusive(ctx, checkpointPrunePrevious, checkpointFirstRecord)
		}, removeRecord, removeRecord, checkpointPrunePrevious},
		{"directory", func(area operationstore.Area) error {
			return area.EnsureDirectory(ctx, "prior")
		}, removeDirectory, removeDirectory, "prior"},
		{"missing ancestor", func(area operationstore.Area) error {
			return area.EnsureDirectory(ctx, "prior")
		}, removeDirectory, removeRecord, "prior"},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := checkpointPublishedFixture(t)
			use := func(call func(operationstore.Area) error) error {
				return checkpointMutateLifecycle(ctx, store, func(tx lifecycle.Transaction) error {
					return call(tx.Operations())
				})
			}
			if err := use(test.prepare); err != nil {
				t.Fatal(err)
			}
			image := newOperationWriteBack(t, store)
			store.synced = image.sync
			interrupted := false
			store.fail = func(point string) error {
				if point == string(checkpointSyncDirectory) {
					interrupted = true
					return errors.New("planted directory fsync failure")
				}
				return nil
			}
			if err := use(test.remove); err == nil || !interrupted {
				t.Fatalf("interrupted removal = %v", err)
			}
			target := filepath.Join(image.parent, "operations", test.absent)
			if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the fsync interruption occurred before unlink: %v", err)
			}
			store.fail = nil
			if err := use(test.retry); err != nil {
				t.Fatal(err)
			}
			store.synced = nil
			image.replay(t)
			if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a successful removal retry left %s after power loss (%v)", test.absent, err)
			}
		})
	}
}
