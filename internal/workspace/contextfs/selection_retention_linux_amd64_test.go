//go:build linux && amd64

package contextfs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func historyNames(t *testing.T, store *Store, record contexts.Record) []int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(revisionDirectory(store, record)), selectionHistoryDir))
	if err != nil {
		t.Fatal(err)
	}
	sequences := []int{}
	for _, entry := range entries {
		sequence, valid := selectionSequenceOf(entry.Name())
		if !valid {
			t.Fatalf("unexpected history entry %s", entry.Name())
		}
		sequences = append(sequences, sequence)
	}
	slices.Sort(sequences)
	return sequences
}

func selectedRecord(t *testing.T, store *Store) contexts.Record {
	t.Helper()
	registry, _, err := store.View(t.Context())
	if err != nil || len(registry.Contexts) != 1 {
		t.Fatalf("registry %+v (%v)", registry, err)
	}
	return registry.Contexts[0]
}

// The 4,097th selection of a context that owns objects is admitted: the
// registry's selection base moves so a window of receipts stays, and every
// receipt below it and every revision no operation names is removed.
func TestTheSelectionAfterTheReceiptBoundMovesTheBaseInAnAppliedContext(t *testing.T) {
	t.Parallel()
	store, sources, record := appliedFixture(t)
	useOperationStore(store)
	for sequence := 2; sequence <= contexts.MaxSelectionReceipts+1; sequence++ {
		if err := replaceInput(store, record, changedSources(sources, fmt.Sprintf("version: %d\n", sequence))); err != nil {
			t.Fatalf("selection %d refused: %v", sequence, err)
		}
	}
	selected := selectedRecord(t, store)
	if selected.SelectionSequence != contexts.MaxSelectionReceipts+1 {
		t.Fatalf("selection sequence %d", selected.SelectionSequence)
	}
	if retainedSelections(selected) >= contexts.MaxSelectionReceipts || selected.SelectionBase < 2 {
		t.Fatalf("the selection base %d keeps %d receipts", selected.SelectionBase, retainedSelections(selected))
	}
	sequences := historyNames(t, store, selected)
	if len(sequences) != retainedSelections(selected) || sequences[0] != selected.SelectionBase || sequences[len(sequences)-1] != selected.SelectionSequence {
		t.Fatalf("history holds %d receipts from %d, want %d from %d", len(sequences), sequences[0], retainedSelections(selected), selected.SelectionBase)
	}
	if names := entryNames(t, store, selected); !slices.Equal(names, []string{selected.Revision}) {
		t.Fatalf("an applied context with no operation kept revisions %d", len(names))
	}
	cursor, read := "", 0
	for {
		page, err := selectionPage(store, selected.Name, cursor)
		if err != nil {
			t.Fatalf("history page after %d receipts: %v", read, err)
		}
		read += len(page.Receipts)
		if page.Used != retainedSelections(selected) {
			t.Fatalf("history reports %d used", page.Used)
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	if read != retainedSelections(selected) {
		t.Fatalf("history read %d receipts, want %d", read, retainedSelections(selected))
	}
}

// A kill after the registry moved the base leaves receipts below it; the next
// selection removes them before it writes its own.
func TestReceiptsBelowAMovedBaseAreRemovedByTheNextSelection(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	record := publish(t, store, "example", sources)
	for sequence := 2; sequence <= 4; sequence++ {
		record = publish(t, store, record.Name, changedSources(sources, fmt.Sprintf("version: %d\n", sequence)))
	}
	moveSelectionBase(t, store, 3)
	if got := historyNames(t, store, record); !slices.Equal(got, []int{1, 2, 3, 4}) {
		t.Fatalf("fixture history %v", got)
	}
	page, err := selectionPage(store, record.Name, "")
	if err != nil || len(page.Receipts) != 2 || page.Used != 2 || page.Next != "" {
		t.Fatalf("history above the base: %+v (%v)", page, err)
	}
	if err := replaceInput(store, record, changedSources(sources, "version: 5\n")); err != nil {
		t.Fatal(err)
	}
	if got := historyNames(t, store, record); !slices.Equal(got, []int{3, 4, 5}) {
		t.Fatalf("history after the next selection %v", got)
	}
}

func moveSelectionBase(t *testing.T, store *Store, base int) {
	t.Helper()
	registry, _, err := store.View(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	registry.Contexts[0].SelectionBase = base
	data, err := encodeRecord(registry, maxRegistry)
	if err != nil {
		t.Fatal(err)
	}
	writePrivate(t, filepath.Join(store.options.Root, "registry.json"), data)
}

func registerOperationOn(t *testing.T, store *Store, record contexts.Record, id string) {
	t.Helper()
	ctx := context.Background()
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{{
		ID: "alpha", Description: "serve alpha", Stage: reconciliation.StageInfrastructureServices, Kind: "ArtifactServer", Object: "alpha",
		Implementation: "artifact-server-nginx-v1", ContentDigest: strings.Repeat("a", 64), Request: []byte(`{"name":"alpha"}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	digest, err := plan.Digest()
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	if err := store.MutateLifecycle(ctx, record.Name, func(tx lifecycle.Transaction) error {
		operations := operationstore.New(tx.Operations(), tx.Logs(), clock)
		operation := operationstore.Operation{
			Version: operationstore.OperationVersion, ID: id, Verb: reconciliation.Apply, Context: record.Name, OwnershipID: record.OwnershipID,
			Revision: record.Revision, PlanDigest: digest, AutomationDigest: strings.Repeat("c", 64),
			Contracts: fixtureOperationContracts(plan), Executable: operationstore.Executable{SHA256: strings.Repeat("d", 64)},
			Closure:  &operationstore.Closure{Digest: strings.Repeat("e", 64), Python: "3.14", Ansible: "2.21.4"},
			Bindings: []string{}, State: reconciliation.OperationRunning, Created: "2026-01-01T00:00:00Z", Updated: "2026-01-01T00:00:00Z",
		}
		_, err := operations.Register(operationstore.WithApplyInvocation(ctx, 1), operation, plan)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// In a context that owns objects, an update keeps the selected revision and
// every revision a retained operation names, and collects the rest.
func TestAnAppliedContextKeepsOnlyTheRevisionsItsOperationsName(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	record := publish(t, store, "example", sources)
	useOperationStore(store)
	registerOperationOn(t, store, record, "op-"+strings.Repeat("a", 32))
	writePrivate(t, filepath.Join(store.options.Root, "contexts", record.Name, "state", "mutation.json"), []byte(mutationJSON("applied", "retained")))
	for _, value := range []string{"version: second\n", "version: third\n"} {
		if err := replaceInput(store, record, changedSources(sources, value)); err != nil {
			t.Fatal(err)
		}
	}
	selected := selectedRecord(t, store)
	want := []string{record.Revision, selected.Revision}
	slices.Sort(want)
	if got := entryNames(t, store, record); !slices.Equal(got, want) {
		t.Fatalf("retained revisions %v, want the operation's and the selected %v", got, want)
	}
	if _, err := os.Lstat(filepath.Join(revisionDirectory(store, record), record.Revision, blobName(0))); err != nil {
		t.Fatalf("the operation's revision lost its files: %v", err)
	}
}
