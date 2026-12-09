//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/contextguard"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/logview"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func selectionPage(store *Store, name, cursor string) (contexts.SelectionHistory, error) {
	var page contexts.SelectionHistory
	err := store.ReadHistory(context.Background(), name, cursor, func(_ lifecycle.ContextIdentity, selections contexts.SelectionHistory, _ operationstore.Area, _ lifecycle.JournalRead) error {
		page = selections
		return nil
	})
	return page, err
}

func receiptFile(store *Store, record contexts.Record, sequence int) string {
	return filepath.Join(filepath.Dir(revisionDirectory(store, record)), selectionHistoryDir, selectionFilename(sequence))
}

func TestSelectionReceiptsUseTheStoreClock(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	now := time.Date(2026, time.January, 2, 3, 4, 5, 123456789, time.FixedZone("fixture", 3600))
	store.options.Clock = func() time.Time { return now }
	record := publish(t, store, "example", sources)
	history, err := selectionPage(store, record.Name, "")
	if err != nil || len(history.Receipts) != 1 || history.Receipts[0].Recorded != "2026-01-02T02:04:05.123456789Z" {
		t.Fatalf("selection = %+v (%v)", history, err)
	}
}

func TestSelectionHistorySurvivesRevisionCollection(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	first := publish(t, store, "example", sources)
	second := publish(t, store, first.Name, changedSources(sources, "second"))
	third := publish(t, store, first.Name, sources)
	entries, err := os.ReadDir(revisionDirectory(store, first))
	if err != nil || len(entries) != 1 || entries[0].Name() != third.Revision {
		t.Fatalf("revision collection retained %v (%v)", entries, err)
	}
	// Receipt reads need the selected manifest for store admission, but
	// neither the collected revisions nor even the selected YAML body.
	if err := os.Remove(filepath.Join(revisionDirectory(store, first), third.Revision, blobName(0))); err != nil {
		t.Fatal(err)
	}
	page, err := selectionPage(store, first.Name, "")
	if err != nil || page.Used != 3 || len(page.Receipts) != 3 || page.Next != "" {
		t.Fatalf("history: %+v (%v)", page, err)
	}
	want := []string{third.Revision, second.Revision, first.Revision}
	for i, receipt := range page.Receipts {
		if receipt.Sequence != 3-i || receipt.Revision != want[i] ||
			i+1 < len(want) && receipt.Previous != want[i+1] || i+1 == len(want) && receipt.Previous != "" {
			t.Fatalf("history link %d: %+v", i, receipt)
		}
	}
}

// A context whose selected revision predates the selection receipts refuses
// only the commands that name it, naming it and its exit; every other
// context, the registry and that context's deletion stay available.
func TestSelectedRevisionRequiresASelectionReceiptPointer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, sources := fixture(t)
	other := publish(t, store, "other", sources)
	record := publish(t, store, "example", sources)
	selectBeforeHistory(t, store, record.Name)
	_, err := selectionPage(store, record.Name, "")
	expectRefusal(t, err, "context example selected its input before selection history, so this build cannot read or change it")
	if reported := diagnostics.Of(err); !strings.Contains(reported[0].Remediation, "bootwright context delete --name example --purge") {
		t.Fatalf("the refusal names no exit: %#v", reported)
	}
	if err := store.ReadLifecycle(ctx, record.Name, func(lifecycle.View) error { return nil }); len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != "context.state" {
		t.Fatalf("a lifecycle read of the legacy context = %v", err)
	}
	if _, _, err := store.View(ctx); err != nil {
		t.Fatalf("the registry with a legacy context refuses: %v", err)
	}
	if page, err := selectionPage(store, other.Name, ""); err != nil || page.Used != 1 {
		t.Fatalf("another context's history: %+v (%v)", page, err)
	}
	publish(t, store, "third", sources)
	if _, err := tryPublish(store, record.Name, changedSources(sources, "changed")); len(diagnostics.Of(err)) != 1 || !strings.HasPrefix(diagnostics.Of(err)[0].Message, "context example selected") {
		t.Fatalf("a new selection over the legacy context = %v", err)
	}
	err = store.TransactDeletion(ctx, record.Name, func(tx contexts.Transaction) error {
		for _, entry := range tx.Registry().Contexts {
			if entry.Name == record.Name {
				if _, err := tx.MutationState(ctx, entry.Name); err != nil {
					return err
				}
				return tx.Delete(ctx, entry)
			}
		}
		return errors.New("the legacy context is not listed")
	})
	if err != nil {
		t.Fatalf("deleting the legacy context: %v", diagnostics.Of(err))
	}
	if registry, _, err := store.View(ctx); err != nil || len(registry.Contexts) != 2 {
		t.Fatalf("after the deletion the registry reads %+v (%v)", registry, err)
	}
}

func selectBeforeHistory(t *testing.T, store *Store, name string) {
	t.Helper()
	registry, _, err := store.View(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i := range registry.Contexts {
		if registry.Contexts[i].Name == name {
			registry.Contexts[i].SelectionSequence, registry.Contexts[i].SelectionDigest = 0, ""
		}
	}
	data, err := encodeRecord(registry, maxRegistry)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.options.Root, "registry.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

type heldSelection struct{ contexts.Selection }

func (s *heldSelection) Read(context.Context) (contexts.Selection, error) { return s.Selection, nil }
func (s *heldSelection) Write(_ context.Context, next contexts.Selection) error {
	s.Selection = next
	return nil
}
func (s *heldSelection) Clear(context.Context, contexts.Selection) error {
	s.Selection = contexts.Selection{}
	return nil
}

func TestEveryCommandNamingAContextSelectedBeforeHistoryRefusesButDeletion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, sources := fixture(t)
	record := publish(t, store, "example", sources)
	selectBeforeHistory(t, store, record.Name)
	refused := func(what string, err error) {
		t.Helper()
		if reported := diagnostics.Of(err); len(reported) != 1 || !strings.HasPrefix(reported[0].Message, "context example selected its input before selection history") {
			t.Fatalf("%s of the legacy context = %v", what, err)
		}
	}
	_, err := store.ReadInputs(ctx, record.Name)
	refused("reading its inputs", err)
	_, err = store.SecretContext(ctx, record.Name)
	refused("reading its secrets", err)
	refused("reading its logs", store.ReadLogs(ctx, record.Name, func(logview.View) error { return nil }))
	refused("the controller view naming it", store.ReadController(ctx, record.Name, func(prerequisites.StorageView) error { return nil }))
	selection := &heldSelection{contexts.Selection{Version: 1, Name: record.Name}}
	service := contexts.New(nil, nil, store, contextguard.Guard{}, nil, contexts.Options{Selection: selection})
	result, err := service.Delete(ctx, contexts.DeleteRequest{Name: record.Name, Purge: true, AllowOrphans: true, SkipConfirmation: true})
	if err != nil || result.Outcome != "deleted" || !result.CurrentCleared {
		t.Fatalf("deleting the legacy context = %+v (%v)", result, diagnostics.Of(err))
	}
	if registry, _, err := store.View(ctx); err != nil || len(registry.Contexts) != 0 {
		t.Fatalf("after the deletion the registry reads %+v (%v)", registry, err)
	}
}

func changedSources(sources desiredstate.Sources, value string) desiredstate.Sources {
	next := sources
	next.Files = []desiredstate.SourceFile{desiredstate.NewSourceFile(sources.Files[0].Path(), []byte(value))}
	return next
}

func TestSelectionHistoryFollowsOnlyRegistryPublication(t *testing.T) {
	for _, point := range []checkpoint{checkpointBeforeRegistryRename, checkpointAfterRegistryRename, checkpointBeforeRevisionCleanup} {
		t.Run(string(point), func(t *testing.T) {
			t.Parallel()
			store, sources := fixture(t)
			first := publish(t, store, "example", sources)
			next := changedSources(sources, "second")
			injected := errors.New("publication interrupted")
			var reached bool
			store.fail = func(at string) error {
				if at == string(point) {
					reached = true
					return injected
				}
				return nil
			}
			err := replaceInput(store, first, next)
			store.fail = nil
			if err == nil || !reached {
				t.Fatalf("interruption at %s: %v", point, diagnostics.Of(err))
			}
			page, err := selectionPage(store, first.Name, "")
			expected := 2
			if point == checkpointBeforeRegistryRename {
				expected = 1
				// Simulate a torn file ahead of the committed pointer.
				if err := os.WriteFile(receiptFile(store, first, 2), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err != nil || page.Used != expected {
				t.Fatalf("history after interruption: %+v (%v)", page, err)
			}
			if point == checkpointBeforeRegistryRename {
				if err := replaceInput(store, first, next); err != nil {
					t.Fatalf("retry: %+v", diagnostics.Of(err))
				}
			}
			page, err = selectionPage(store, first.Name, "")
			if err != nil || page.Used != 2 || page.Receipts[0].Previous != first.Revision {
				t.Fatalf("retry history: %+v (%v)", page, err)
			}
		})
	}
}

func TestSelectionHistoryReprovesReceiptBeforeRegistryRename(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	first := publish(t, store, "example", sources)
	store.fail = func(at string) error {
		if at == string(checkpointBeforeRegistryRename) {
			return os.WriteFile(receiptFile(store, first, 2), []byte("{}\n"), 0600)
		}
		return nil
	}
	err := replaceInput(store, first, changedSources(sources, "next"))
	store.fail = nil
	expectRefusal(t, err, "context example cannot verify desired selection receipt 2")
	page, err := selectionPage(store, first.Name, "")
	if err != nil || page.Used != 1 || page.Receipts[0].Revision != first.Revision {
		t.Fatalf("substitution moved selected input: %+v %v", page, err)
	}
}

func TestSelectionHistoryCursorAndDamagedLink(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	record := publish(t, store, "example", sources)
	for index := range contexts.SelectionPageSize {
		record = publish(t, store, record.Name, changedSources(sources, fmt.Sprintf("version: %d\n", index)))
	}
	first, err := selectionPage(store, record.Name, "")
	if err != nil || len(first.Receipts) != contexts.SelectionPageSize || first.Next == "" {
		t.Fatalf("first page: %+v %v", first, err)
	}
	older, err := selectionPage(store, record.Name, first.Next)
	if err != nil || older.Next != "" || len(older.Receipts) != 1 || older.Receipts[0].Sequence != 1 {
		t.Fatalf("older page: %+v %v", older, err)
	}
	for _, cursor := range []string{"1.invalid", strings.Repeat("x", 70)} {
		_, err := selectionPage(store, record.Name, cursor)
		expectRefusal(t, err, "desired selection history cursor is invalid or its selection has changed")
	}
	if err := os.WriteFile(receiptFile(store, record, 1), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = selectionPage(store, record.Name, first.Next)
	expectRefusal(t, err, "context example cannot verify desired selection receipt 1")
	record = publish(t, store, record.Name, changedSources(sources, "version: last\n"))
	_, err = selectionPage(store, record.Name, first.Next)
	expectRefusal(t, err, "desired selection history cursor is invalid or its selection has changed")
	if err := os.Remove(receiptFile(store, record, record.SelectionSequence)); err != nil {
		t.Fatal(err)
	}
	_, err = selectionPage(store, record.Name, "")
	expectRefusal(t, err, "context example cannot verify desired selection receipt 66")
	expectRefusal(t, replaceInput(store, record, sources), "context example cannot verify desired selection receipt 66")
	if err := store.MutateLifecycle(t.Context(), record.Name, func(lifecycle.Transaction) error { return nil }); err != nil {
		t.Fatalf("missing receipt blocked exact lifecycle admission: %+v", diagnostics.Of(err))
	}
}

func TestSelectionReceiptCapacityLeavesLifecycleAvailable(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	record := publish(t, store, "example", sources)
	registry, _, err := store.View(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Only the declared head is needed to exercise the pre-allocation
	// limit. This fixture leaves all revision bytes and runtime state intact.
	registry.Contexts[0].SelectionSequence = maxSelectionSequence
	registry.Contexts[0].SelectionBase = maxSelectionSequence
	data, err := encodeRecord(registry, maxRegistry)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.options.Root, "registry.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	expectRefusal(t, replaceInput(store, record, changedSources(sources, "full")), "context example has reached its desired selection history limit")
	requireRemedy(t, replaceInput(store, record, changedSources(sources, "full")), []string{"bootwright context delete --name example --purge", "bootwright context init --name example"}, []string{"destroy --context", "--allow-orphans"})
	entries, err := os.ReadDir(revisionDirectory(store, record))
	if err != nil || !slices.EqualFunc(entries, []string{record.Revision}, func(entry os.DirEntry, name string) bool { return entry.Name() == name }) {
		t.Fatalf("capacity refusal allocated input: %v %v", entries, err)
	}
	if err := store.MutateLifecycle(t.Context(), record.Name, func(lifecycle.Transaction) error { return nil }); err != nil {
		t.Fatalf("receipt capacity blocked lifecycle: %+v", diagnostics.Of(err))
	}
	if !validSelectionFilename(selectionFilename(maxSelectionSequence)) ||
		validSelectionFilename(selectionFilename(maxSelectionSequence+1)) {
		t.Fatalf("receipt filenames do not enforce limit %d", maxSelectionSequence)
	}
}

func requireRemedy(t *testing.T, err error, want, unwanted []string) {
	t.Helper()
	reported := diagnostics.Of(err)
	if len(reported) != 1 {
		t.Fatalf("want one diagnostic, got %#v", reported)
	}
	remedy := reported[0].Remediation
	for _, fragment := range want {
		if !strings.Contains(remedy, fragment) {
			t.Fatalf("the remedy %q does not name %q", remedy, fragment)
		}
	}
	for _, fragment := range unwanted {
		if strings.Contains(remedy, fragment) {
			t.Fatalf("the remedy %q names %q", remedy, fragment)
		}
	}
}

// The selection bound is freed only by deleting the context, so each remedy
// leads with the deletion that fits its evidence: a plain one over pristine
// evidence, the destroy that takes back what protected evidence owns before
// it, and the orphan acknowledgement, with its warning, only over evidence
// that cannot be read.
func TestTheSelectionLimitNamesOnlyExitsThatFreeIt(t *testing.T) {
	t.Parallel()
	purge := "bootwright context delete --name example --purge"
	recreate := "bootwright context init --name example"
	for name, row := range map[string]struct {
		evidence string
		want     []string
		unwanted []string
	}{
		"pristine":  {pristineMutation, []string{purge, recreate}, []string{"destroy", "--allow-orphans", "Continue or destroy"}},
		"protected": {mutationJSON("applied", "retained"), []string{"bootwright destroy --context example", purge, recreate}, []string{"--allow-orphans"}},
		"unread":    {"{", []string{purge + " --allow-orphans", "<new-name>", "never use example for a context again"}, []string{"destroy"}},
	} {
		t.Run(name, func(t *testing.T) {
			tx := &transaction{evidence: map[string][]byte{"example": []byte(row.evidence)}}
			remedy := tx.selectionExit(t.Context(), nil, "example")
			for _, fragment := range row.want {
				if !strings.Contains(remedy, fragment) {
					t.Fatalf("the remedy %q does not name %q", remedy, fragment)
				}
			}
			for _, fragment := range row.unwanted {
				if strings.Contains(remedy, fragment) {
					t.Fatalf("the remedy %q names %q", remedy, fragment)
				}
			}
			if name == "protected" && strings.Index(remedy, "destroy") > strings.Index(remedy, "delete") {
				t.Fatalf("the remedy %q does not take back what the context owns before deleting it", remedy)
			}
		})
	}
}
