//go:build linux && amd64

package contextfs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func appliedFixture(t *testing.T) (*Store, desiredstate.Sources, contexts.Record) {
	t.Helper()
	store, sources := fixture(t)
	record := publish(t, store, "example", sources)
	writePrivate(t, filepath.Join(store.options.Root, "contexts", record.Name, "state", "mutation.json"), []byte(mutationJSON("applied", "retained")))
	return store, sources, record
}

func killedStage(t *testing.T, store *Store, record contexts.Record, index int) string {
	t.Helper()
	stage := filepath.Join(revisionDirectory(store, record), fmt.Sprintf("%s%032x", revisionStagePrefix, index))
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	writePrivate(t, filepath.Join(stage, "file-0000"), []byte("version: killed\n"))
	return stage
}

func entryNames(t *testing.T, store *Store, record contexts.Record) []string {
	t.Helper()
	entries, err := os.ReadDir(revisionDirectory(store, record))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// A stage name is never selectable, so the stages killed publications leave
// in a context that owns objects cannot hold the revision bound.
func TestKilledStagesNeverHoldTheRevisionBoundOfAnAppliedContext(t *testing.T) {
	t.Parallel()
	store, sources, record := appliedFixture(t)
	for index := range maxRevisions - 1 {
		killedStage(t, store, record, index)
	}
	next := changedSources(sources, "version: next\n")
	if err := replaceInput(store, record, next); err != nil {
		t.Fatalf("an update over killed stages refused: %v", err)
	}
	selected := requireSelectedInput(t, store, record, next.Files[0].Bytes(), 2)
	for _, name := range entryNames(t, store, record) {
		if strings.HasPrefix(name, revisionStagePrefix) {
			t.Fatalf("a killed stage survived the update: %s", name)
		}
	}
	if selected.Revision == record.Revision {
		t.Fatal("the update selected no new revision")
	}
}

func TestAKilledStageIsCollectedBeforeAnyUpdateOfAnAppliedContext(t *testing.T) {
	t.Parallel()
	store, sources, record := appliedFixture(t)
	stage := killedStage(t, store, record, 1)
	next := changedSources(sources, "version: next\n")
	if err := replaceInput(store, record, next); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stage); !os.IsNotExist(err) {
		t.Fatalf("the killed stage was kept: %v", err)
	}
	requireSelectedInput(t, store, record, next.Files[0].Bytes(), 2)
}

// An unselected entry whose content no longer proves its address is moved
// aside and its content published again, so the same files stay selectable
// without a destroy.
func TestADamagedUnselectedRevisionIsReplacedByItsRepublication(t *testing.T) {
	t.Parallel()
	store, sources, record := appliedFixture(t)
	next := changedSources(sources, "version: next\n")
	if err := replaceInput(store, record, next); err != nil {
		t.Fatal(err)
	}
	replaceFile(t, retainedPath(store, record, record.Revision, "file-0000"), []byte("version: damaged\n"))
	if err := replaceInput(store, record, sources); err != nil {
		t.Fatalf("republishing the damaged revision's files refused: %v", err)
	}
	selected := requireSelectedInput(t, store, record, sources.Files[0].Bytes(), 2)
	if selected.Revision != record.Revision {
		t.Fatalf("the republication selected %s, not the address %s", selected.Revision, record.Revision)
	}
	for _, name := range entryNames(t, store, record) {
		if strings.HasPrefix(name, revisionStagePrefix) {
			t.Fatalf("the damaged entry was kept aside: %s", name)
		}
	}
}

// A damaged selected revision names its damage, and an update to other files,
// which selects a new revision, stays open.
func TestADamagedSelectedRevisionRefusesWithItsDamageAndRemedy(t *testing.T) {
	t.Parallel()
	store, sources, record := appliedFixture(t)
	replaceFile(t, retainedPath(store, record, record.Revision, "file-0000"), []byte("version: damaged\n"))
	ctx := context.Background()
	err := store.Transact(ctx, false, sources.Roots, func(tx contexts.Transaction) error {
		_, err := tx.Unchanged(ctx, record.Name, sources.Roots[0], sources)
		return err
	})
	requireDamagedSelection(t, err, record)
	requireDamagedSelection(t, replaceInput(store, record, sources), record)
	next := changedSources(sources, "version: next\n")
	if err := replaceInput(store, record, next); err != nil {
		t.Fatalf("an update to other files refused: %v", err)
	}
	requireSelectedInput(t, store, record, next.Files[0].Bytes(), 2)
}

func requireDamagedSelection(t *testing.T, err error, record contexts.Record) {
	t.Helper()
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "context.state" ||
		!strings.Contains(reported[0].Message, "selected input revision "+record.Revision+" of context example is damaged") {
		t.Fatalf("a damaged selected revision reported %v %#v", err, reported)
	}
	requireRemedy(t, err, []string{"bootwright context update --name example --input-dir <dir>", "files that differ"}, nil)
}
