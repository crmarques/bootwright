//go:build linux && amd64

package contextfs

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func inputCapacityOf(t *testing.T, store *Store, name string) lifecycle.InputCapacity {
	t.Helper()
	var capacity lifecycle.InputCapacity
	err := store.ReadLifecycle(t.Context(), name, func(view lifecycle.View) error {
		var err error
		capacity, err = view.InputCapacity(t.Context())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return capacity
}

// The counts a view reports are the ones the writer refuses at: the selection
// history at its last receipt and the revision directory at its limit, each
// refusing the update that the count one below admits.
func TestInputCapacityAgreesWithAdmission(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	record := publish(t, store, "example", sources)
	if capacity := inputCapacityOf(t, store, record.Name); capacity.Selections != 1 || capacity.Revisions != 1 ||
		capacity.SelectionLimit != contexts.MaxSelectionReceipts || capacity.RevisionLimit != maxRevisions {
		t.Fatalf("capacity after one publication = %+v", capacity)
	}
	writePrivate(t, filepath.Join(store.options.Root, "contexts", record.Name, "state", "mutation.json"), []byte(`{"version":1,"operation":"applied","ownership":"retained"}`+"\n"))
	for index := range maxRevisions - 2 {
		if err := os.Mkdir(filepath.Join(revisionDirectory(store, record), fmt.Sprintf("rev-%032x", index)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if capacity := inputCapacityOf(t, store, record.Name); capacity.Revisions != maxRevisions-1 {
		t.Fatalf("revisions beside %d retained directories = %d", maxRevisions-1, capacity.Revisions)
	}
	if err := replaceInput(store, record, changedSources(sources, "last")); err != nil {
		t.Fatalf("an update at one revision below the limit refused: %v", err)
	}
	if capacity := inputCapacityOf(t, store, record.Name); capacity.Revisions != maxRevisions || capacity.Selections != 2 {
		t.Fatalf("capacity at the revision limit = %+v", capacity)
	}
	expectRefusal(t, replaceInput(store, record, changedSources(sources, "over")), "retained revision count exceeds its limit")
}
