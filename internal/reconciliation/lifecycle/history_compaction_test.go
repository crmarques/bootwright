package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// cycleBlocks names a plan of count blocks.
func cycleBlocks(count int) []string {
	blocks := make([]string, count)
	for index := range blocks {
		blocks[index] = fmt.Sprintf("block-%03d", index)
	}
	return blocks
}

// cycle applies and then destroys the whole context once, requiring both to complete.
func cycle(t *testing.T, h *harness, round int) {
	t.Helper()
	ctx := context.Background()
	applied, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err != nil || applied.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("cycle %d: the apply = %+v (%v: %+v)", round, applied, err, diagnostics.Of(err))
	}
	removed, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err != nil || removed.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("cycle %d: the destroy = %+v (%v: %+v)", round, removed, err, diagnostics.Of(err))
	}
}

// A lab context cycles apply and destroy of a 256-block plan 50 times without
// reaching any operation bound: each fresh apply over the completed whole
// destroy replaces the history before it with a checked summary, so the area
// holds at most one cycle's operations beside it (WP8.21, OD63).
func TestFiftyApplyAndDestroyCyclesStayWithinTheOperationBounds(t *testing.T) {
	t.Parallel()
	requireCycles(t, 256, 50)
}

// requireCycles cycles a plan of blocks rounds times, holding the area to one
// cycle's operations and the summary to every cycle before the last.
func requireCycles(t *testing.T, blocks, rounds int) {
	t.Helper()
	h := newHarness(t, cycleBlocks(blocks)...)
	store := operationstore.New(h.workspace.area, h.workspace.logArea, killClock)
	for round := 1; round <= rounds; round++ {
		cycle(t, h, round)
		if _, directories := operations(t, h.workspace); len(directories) > 2 {
			t.Fatalf("cycle %d leaves %d operation directories, want at most the apply and destroy of one cycle", round, len(directories))
		}
		if entries := areaEntries(h.workspace.area, ""); entries > operationstore.MaxEntries/4 {
			t.Fatalf("cycle %d leaves %d entries in the operation area", round, entries)
		}
	}
	summary, found, err := store.Summary(context.Background())
	if err != nil || !found {
		t.Fatalf("the history summary after %d cycles = %+v, %v (%v)", rounds, summary, found, err)
	}
	if summary.Cycles != rounds-1 || summary.Operations != 2*(rounds-1) || len(summary.Lingering) != 0 {
		t.Fatalf("the history summary after %d cycles = %+v, want %d cycles, twice as many operations, nothing lingering", rounds, summary, rounds-1)
	}
}

func TestApplyAndDestroyCyclesOfASmallPlanCompactEachCycle(t *testing.T) {
	t.Parallel()
	requireCycles(t, 3, 50)
}

// keptHistory is a history hold that always holds, or fails, as a custody
// record that still needs the history would.
type keptHistory struct{ err error }

func (k keptHistory) HoldsHistory(context.Context, Transaction) (bool, error) {
	return k.err == nil, k.err
}

func keepHistory(h *harness, hold keptHistory) {
	h.reconfigure(func(c *TestConfig) { c.Options.HistoryHolds = []HistoryHold{hold} })
}

// A fresh apply over a completed whole destroy that owns nothing replaces the
// history with the summary history then reports beside the one operation and
// receipt after it, which link to no retired operation.
func TestHistoryAfterACompactionReportsTheSummaryBesideTheOperationsAfterIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDiffHarness(t, "alpha")
	journalled(t, f.harness)
	f.apply(t)
	destroyID := f.destroy(t)
	recreatedID := f.apply(t)
	result, err := f.service.Status(ctx, StatusRequest{ContextName: testContextName, History: true})
	if err != nil {
		t.Fatal(err)
	}
	h := result.History
	if h == nil || h.Current != recreatedID || len(h.Operations) != 1 || h.Operations[0].PreviousPublished != "" ||
		len(h.Invocations) != 3 || len(h.Invocations[0].Operations) != 0 || len(h.Invocations[1].Operations) != 0 ||
		h.Operations[0].Blocks[0].Attempts[0].Invocation != 3 {
		t.Fatalf("history after the compaction = %+v", h)
	}
	if s := h.Summary; s == nil || s.Cycles != 1 || s.Operations != 2 || s.Through.Operation != destroyID || len(s.Lingering) != 0 {
		t.Fatalf("the summary history reports = %+v", h.Summary)
	}
	if _, directories := operations(t, f.workspace); len(directories) != 1 || directories[0] != recreatedID {
		t.Fatalf("the operation area after the compaction holds %q", directories)
	}
}

func TestReservationTrimFollowsTheCompactionCommitAndDirectoryCleanup(t *testing.T) {
	t.Parallel()
	f := newDiffHarness(t, "alpha")
	calls := 0
	f.reconfigure(func(c *TestConfig) {
		c.Options.TrimHistoryReservations = func(ctx context.Context, _ Transaction) error {
			calls++
			store := operationstore.New(f.workspace.area, f.workspace.logArea, killClock)
			index, err := store.Index(ctx)
			if err != nil || index.Current != "" || index.Update != "" || index.Summary == "" {
				t.Fatalf("reservation trim ran beside index %+v (%v)", index, err)
			}
			if claimed, err := store.Claimed(ctx); err != nil || len(claimed) != 0 {
				t.Fatalf("reservation trim ran beside operation directories %q (%v)", claimed, err)
			}
			return nil
		}
	})
	f.apply(t)
	if calls != 0 {
		t.Fatal("an initial apply trimmed reservations without a compaction")
	}
	f.destroy(t)
	f.apply(t)
	if calls != 1 {
		t.Fatalf("the compacting apply trimmed reservations %d times", calls)
	}
}

// A history hold that holds or cannot answer keeps the history, and the apply
// registers over the destroy as it does without compaction.
func TestAHistoryHoldKeepsTheHistory(t *testing.T) {
	t.Parallel()
	for name, hold := range map[string]keptHistory{"holding": {}, "failing": {err: errors.New("custody unreadable")}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDiffHarness(t, "alpha")
			keepHistory(f.harness, hold)
			applyID := f.apply(t)
			destroyID := f.destroy(t)
			recreatedID := f.apply(t)
			result, err := f.service.Status(context.Background(), StatusRequest{ContextName: testContextName, History: true})
			if err != nil {
				t.Fatal(err)
			}
			if h := result.History; h.Summary != nil || len(h.Operations) != 3 || h.Operations[0].ID != applyID ||
				h.Operations[2].ID != recreatedID || h.Operations[2].PreviousPublished != destroyID {
				t.Fatalf("a held history = %+v", h)
			}
		})
	}
}

func TestCompactionKeepsHistoryWhenSecretBindingsCannotBeListed(t *testing.T) {
	t.Parallel()
	f := newDiffHarness(t, "alpha")
	f.apply(t)
	destroyID := f.destroy(t)
	f.binder.bindingsErr = errors.New("custody unreadable")
	f.reconfigure(func(c *TestConfig) {
		c.Options.TrimHistoryReservations = func(context.Context, Transaction) error {
			t.Error("reservation trim ran without a readable bindings inventory")
			return nil
		}
	})
	applyID := f.apply(t)

	ctx := context.Background()
	store := operationstore.New(f.workspace.area, f.workspace.logArea, killClock)
	if _, found, err := store.Summary(ctx); err != nil || found {
		t.Fatalf("summary with an unreadable binding list = %v (%v), want no summary", found, err)
	}
	applied, err := store.ReadOperation(ctx, applyID)
	if err != nil || applied.PreviousPublished != destroyID {
		t.Fatalf("the apply links to %q (%v), want %q", applied.PreviousPublished, err, destroyID)
	}
}

func TestAbandonmentInventoryIncludesCompactedHoldings(t *testing.T) {
	t.Parallel()
	h := unprovedEnrollment(t)
	ctx := t.Context()
	removed, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true,
		Command: Command{Relaxations: abandoning("enrollment")}})
	if err != nil || removed.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("abandoning destroy = %+v (%v)", removed, err)
	}
	h.capability.outcomeFor, h.capability.observeErr = nil, nil
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	store := lineageReader(h)
	summary, found, err := store.Summary(ctx)
	if err != nil || !found || !slices.ContainsFunc(summary.Lingering, func(holding operationstore.Lingering) bool {
		return holding.Block == "enrollment" && holding.Life == reconciliation.LifeAbandoned
	}) {
		t.Fatalf("summary over the abandoning destroy = %+v, %v (%v)", summary, found, err)
	}
	inventory, err := ReadInventory(ctx, store)
	if err != nil || !slices.ContainsFunc(inventory, func(object reconciliation.OwnedObject) bool {
		return object.Object == "enrollment" && object.HeldLife() == reconciliation.LifeAbandoned
	}) {
		t.Fatalf("abandonment inventory after compaction = %+v (%v)", inventory, err)
	}
}
