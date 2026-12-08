package operationstore

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// completedCycle registers and completes an apply under its own receipt and
// then the whole destroy of it, as one apply and destroy cycle leaves them.
func completedCycle(t *testing.T, store *Store, area *memoryArea, applyID, destroyID string) {
	t.Helper()
	ctx := context.Background()
	plan := testPlan(t, "alpha")
	apply := testOperation(t, plan)
	apply.ID = applyID
	sequence, err := store.AdmitApplyInvocation(ctx, ApplyInvocation{Revision: apply.Revision, EntryPoint: "apply"}, apply, plan, true)
	if err != nil {
		t.Fatal(err)
	}
	apply.ApplyInvocation = sequence
	stored, err := store.Register(WithApplyInvocation(ctx, sequence), apply, plan)
	if err != nil {
		t.Fatal(err)
	}
	runPass(t, store, area, stored, plan, reconciliation.BlockDone)
	stored.State = reconciliation.OperationDone
	if err := store.UpdateOperation(ctx, stored); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishApplyInvocation(ctx, sequence, InvocationSucceeded); err != nil {
		t.Fatal(err)
	}
	removal, inverse := removalOver(t, plan, destroyID, applyID)
	if stored, err = store.Register(ctx, removal, inverse); err != nil {
		t.Fatal(err)
	}
	runPass(t, store, area, stored, inverse, reconciliation.BlockDone)
	stored.State = reconciliation.OperationDone
	if err := store.UpdateOperation(ctx, stored); err != nil {
		t.Fatal(err)
	}
}

const (
	firstApply    = "op-a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	firstDestroy  = "op-d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1"
	secondApply   = "op-a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2"
	secondDestroy = "op-d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2"
)

func abandoned(block string) Lingering {
	return Lingering{Block: block, Kind: "ArtifactServer", Object: block, Life: reconciliation.LifeAbandoned}
}

func requireCompacted(t *testing.T, store *Store, compaction Compaction) HistorySummary {
	t.Helper()
	ctx := context.Background()
	compacted, err := store.Compact(ctx, compaction)
	if err != nil || !compacted {
		t.Fatalf("the compaction over %s = %v (%+v)", compaction.Through, compacted, diagnostics.Of(err))
	}
	summary, found, err := store.Summary(ctx)
	if err != nil || !found {
		t.Fatalf("the summary after the compaction = %v (%v)", found, err)
	}
	return summary
}

// rootNames lists the area's root, directories and records alike.
func rootNames(t *testing.T, area *memoryArea) []string {
	t.Helper()
	entries, err := area.Entries(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	return names
}

// A fresh apply over a completed whole destroy replaces every operation, the
// invocation ledger and the earlier summary with one summary the index names
// by its digest; a later cycle folds the earlier one in, a new ledger starts
// its receipts again from one, and lingering holdings stay, the newest
// of each block.
func TestACompactionReplacesTheHistoryWithACheckedSummary(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	completedCycle(t, store, area, firstApply, firstDestroy)
	summary := requireCompacted(t, store, Compaction{Through: firstDestroy, Lingering: []Lingering{abandoned("alpha")}})
	if summary.Cycles != 1 || summary.Operations != 2 || summary.Invocations != 1 || !slices.Equal(summary.Compacted, []string{firstApply, firstDestroy}) ||
		summary.Through.Operation != firstDestroy || len(summary.Lingering) != 1 || summary.Lingering[0].Operation != firstDestroy || summary.Ledger == "" {
		t.Fatalf("the first summary = %+v", summary)
	}
	index, err := store.Index(ctx)
	if err != nil || index.Current != "" || index.Summary == "" {
		t.Fatalf("the index after the compaction = %+v (%v)", index, err)
	}
	if names := rootNames(t, area); !slices.Equal(names, []string{summaryPath(index.Summary), indexPath}) {
		t.Fatalf("the area root after the compaction = %q, want only the summary and the index", names)
	}
	completedCycle(t, store, area, secondApply, secondDestroy)
	receipts, err := store.ApplyInvocations(ctx)
	if err != nil || len(receipts) != 1 || receipts[0].Sequence != 1 {
		t.Fatalf("the receipts after the compaction = %+v (%v), want a new ledger from sequence 1", receipts, err)
	}
	summary = requireCompacted(t, store, Compaction{Through: secondDestroy, Lingering: []Lingering{abandoned("alpha"), abandoned("bravo")}})
	if summary.Cycles != 2 || summary.Operations != 4 || summary.Invocations != 2 || !slices.Equal(summary.Compacted, []string{secondApply, secondDestroy}) ||
		len(summary.Lingering) != 2 || summary.Lingering[0].Operation != secondDestroy || summary.Since != "2026-09-11T12:00:00Z" {
		t.Fatalf("the second summary = %+v", summary)
	}
	if names := rootNames(t, area); len(names) != 2 {
		t.Fatalf("the area root after the second compaction = %q, want only the summary and the index", names)
	}
}

func TestCompactionPreservesANewLedgerWithIdenticalReceipts(t *testing.T) {
	ctx := t.Context()
	_, area := newStore(t)
	clock := func() time.Time { return time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC) }
	store := New(area, area.logs, clock)
	completedCycle(t, store, area, firstApply, firstDestroy)
	requireCompacted(t, store, Compaction{Through: firstDestroy})
	completedCycle(t, store, area, secondApply, secondDestroy)
	receipts, err := store.ApplyInvocations(ctx)
	if err != nil || len(receipts) != 1 || receipts[0].Outcome != InvocationSucceeded {
		t.Fatalf("the active ledger after a compaction = %+v (%v), want one successful apply", receipts, err)
	}
}

func TestCompactedOperationRecordsMatchTheirGoldens(t *testing.T) {
	ctx := t.Context()
	store, area := newStore(t)
	completedCycle(t, store, area, firstApply, firstDestroy)
	requireCompacted(t, store, Compaction{Through: firstDestroy, Lingering: []Lingering{
		abandoned("alpha"),
		{Block: "bravo", Kind: "Machine", Object: "bravo", Life: reconciliation.LifeRetained},
		{Block: "charlie", Life: reconciliation.LifeLeaving},
	}})
	completedCycle(t, store, area, secondApply, secondDestroy)
	index, err := store.Index(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyInvocations(ctx); err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "compacted-index", area.files[indexPath], true)
	matchesGolden(t, "history-summary", area.files[summaryPath(index.Summary)], true)
	matchesGolden(t, "compacted-invocation-ledger", area.files[ApplyInvocationRecordPath], true)
}

func TestCompactionReleasesTheLastRetiredLogWhenTheNextOperationRegisters(t *testing.T) {
	ctx := t.Context()
	_, area := newStore(t)
	logs := &retainingArea{memoryArea: area.logs}
	store := New(area, logs, fixedClock())
	completedCycle(t, store, area, firstApply, firstDestroy)
	requireCompacted(t, store, Compaction{Through: firstDestroy})
	if len(logs.released) != 1 || !slices.Equal(logs.released[0], []string{firstApply}) {
		t.Fatalf("before a new registration, compaction released %v, want the old apply log", logs.released)
	}
	completedCycle(t, store, area, secondApply, secondDestroy)
	if _, err := store.Reclaim(ctx); err != nil {
		t.Fatal(err)
	}
	if len(logs.released) != 2 || !slices.Equal(logs.released[1], []string{firstApply, firstDestroy}) {
		t.Fatalf("after a new registration, compaction released %v, want both retired logs", logs.released)
	}
}

// Every read holds the summary to the digest the index names: changed bytes
// refuse as damage, and a missing summary as a missing record.
func TestASummaryWhoseBytesMovedRefuses(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	completedCycle(t, store, area, firstApply, firstDestroy)
	requireCompacted(t, store, Compaction{Through: firstDestroy})
	index, err := store.Index(ctx)
	if err != nil {
		t.Fatal(err)
	}
	target := summaryPath(index.Summary)
	held := area.files[target]
	area.files[target] = []byte(strings.Replace(string(held), `"cycles":1`, `"cycles":7`, 1))
	if _, _, err := store.Summary(ctx); !refusedAs(err, "engine.records-damaged") {
		t.Fatalf("a summary whose bytes moved read %v, want engine.records-damaged", diagnostics.Of(err))
	}
	if _, err := store.ApplyInvocations(ctx); !refusedAs(err, "engine.records-damaged") {
		t.Fatalf("the ledger beside a moved summary read %v, want engine.records-damaged", diagnostics.Of(err))
	}
	delete(area.files, target)
	if _, _, err := store.Summary(ctx); !refusedAs(err, "operations.record-missing") {
		t.Fatalf("a missing summary read %v, want operations.record-missing", diagnostics.Of(err))
	}
}

func TestAForeignSummaryRefusesAsForeignOwnership(t *testing.T) {
	ctx := t.Context()
	store, area := newStore(t)
	completedCycle(t, store, area, firstApply, firstDestroy)
	summary := requireCompacted(t, store, Compaction{Through: firstDestroy})
	summary.OwnershipID = "ctx-" + strings.Repeat("ef", 16)
	data, err := encode(summary, MaxSummaryBytes)
	if err != nil {
		t.Fatal(err)
	}
	digest := summaryDigest(data)
	area.files[summaryPath(digest)] = data
	area.files[indexPath], err = encode(Index{Version: IndexVersion, Summary: digest}, MaxIndexBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Summary(ctx); !errors.Is(err, ErrForeignOwner) {
		t.Fatalf("the foreign summary read %v, want the foreign owner refusal", err)
	}
}

// What the compaction cannot prove is all the context's history keeps it,
// writing nothing: a directory the index does not reach, a suspension record,
// a staged or unfinished destroy, an index naming another operation, and
// lingering holdings that would pass their bound.
func TestACompactionKeepsAHistoryItCannotProveComplete(t *testing.T) {
	ctx := context.Background()
	for name, arrange := range map[string]func(*testing.T, *Store, *memoryArea) Compaction{
		"an unreached directory": func(t *testing.T, _ *Store, area *memoryArea) Compaction {
			area.directories["op-0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e"] = true
			area.files["op-0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e/blocks/alpha/state.json"] = []byte("{}\n")
			return Compaction{Through: firstDestroy}
		},
		"a suspension record": func(t *testing.T, _ *Store, area *memoryArea) Compaction {
			area.files[firstApply+"/suspensions/alpha.json"] = []byte("{}\n")
			return Compaction{Through: firstDestroy}
		},
		"another current operation": func(t *testing.T, _ *Store, _ *memoryArea) Compaction {
			return Compaction{Through: firstApply}
		},
		"an unfinished destroy": func(t *testing.T, store *Store, _ *memoryArea) Compaction {
			removal, err := store.ReadOperation(ctx, firstDestroy)
			if err != nil {
				t.Fatal(err)
			}
			removal.State = reconciliation.OperationFailed
			if err := store.UpdateOperation(ctx, removal); err != nil {
				t.Fatal(err)
			}
			return Compaction{Through: firstDestroy}
		},
		"lingering past its bound": func(t *testing.T, _ *Store, _ *memoryArea) Compaction {
			compaction := Compaction{Through: firstDestroy}
			for index := range MaxLingering + 1 {
				compaction.Lingering = append(compaction.Lingering, abandoned(fmt.Sprintf("block-%04d", index)))
			}
			if _, kept := mergeLingering(nil, compaction.Lingering[:MaxLingering], firstDestroy); kept {
				t.Fatal("lingering holdings at their bound are kept as past it")
			}
			return compaction
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, area := newStore(t)
			completedCycle(t, store, area, firstApply, firstDestroy)
			compaction := arrange(t, store, area)
			before, directories := maps.Clone(area.files), maps.Clone(area.directories)
			compacted, err := store.Compact(ctx, compaction)
			if err != nil || compacted {
				t.Fatalf("the compaction = %v (%v), want the history kept", compacted, err)
			}
			if !maps.EqualFunc(area.files, before, slices.Equal) || !maps.Equal(area.directories, directories) {
				t.Fatal("a compaction that kept the history wrote to the area")
			}
		})
	}
}

// killingArea dies at its kill-th durable write: that write and every later
// one fail, as they do once the process holding the area is gone.
type killingArea struct {
	*memoryArea
	kill, writes int
}

var errKilled = errors.New("killed")

func (a *killingArea) write() error {
	a.writes++
	if a.writes >= a.kill {
		return errKilled
	}
	return nil
}

func (a *killingArea) EnsureDirectory(ctx context.Context, target string) error {
	if err := a.write(); err != nil {
		return err
	}
	return a.memoryArea.EnsureDirectory(ctx, target)
}

func (a *killingArea) WriteExclusive(ctx context.Context, target string, data []byte) error {
	if err := a.write(); err != nil {
		return err
	}
	return a.memoryArea.WriteExclusive(ctx, target, data)
}

func (a *killingArea) Replace(ctx context.Context, target string, data, expected []byte) error {
	if err := a.write(); err != nil {
		return err
	}
	return a.memoryArea.Replace(ctx, target, data, expected)
}

func (a *killingArea) RemoveDirectory(ctx context.Context, target string) error {
	if err := a.write(); err != nil {
		return err
	}
	return a.memoryArea.RemoveDirectory(ctx, target)
}

func (a *killingArea) RemoveRecord(ctx context.Context, target string, expected []byte) error {
	if err := a.write(); err != nil {
		return err
	}
	return a.memoryArea.RemoveRecord(ctx, target, expected)
}

func cloneArea(area *memoryArea) *memoryArea {
	clone := emptyArea()
	clone.files, clone.directories, clone.logs = maps.Clone(area.files), maps.Clone(area.directories), emptyArea()
	return clone
}

// A second compaction killed at any of its writes leaves either the whole
// history the index reaches or the summary the index names beside what it
// retired, the earlier summary and the retired ledger, whose directories no
// longer read as started; the next run, a compaction before the commit and
// any reclaim after it, converges on exactly what the uninterrupted
// compaction leaves.
func TestACompactionKilledAtAnyWriteConvergesOnTheNextRun(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	completedCycle(t, store, area, firstApply, firstDestroy)
	requireCompacted(t, store, Compaction{Through: firstDestroy})
	completedCycle(t, store, area, secondApply, secondDestroy)
	compaction := Compaction{Through: secondDestroy, Lingering: []Lingering{abandoned("alpha")}}
	uninterrupted := cloneArea(area)
	counting := &killingArea{memoryArea: uninterrupted, kill: 1 << 30}
	if compacted, err := New(counting, uninterrupted.logs, fixedClock()).Compact(ctx, compaction); err != nil || !compacted {
		t.Fatalf("the uninterrupted compaction = %v (%v)", compacted, err)
	}
	if counting.writes < 6 {
		t.Fatalf("the uninterrupted compaction made %d durable writes, want its summary, index and removals", counting.writes)
	}
	for kill := 1; kill <= counting.writes; kill++ {
		held := cloneArea(area)
		killed := &killingArea{memoryArea: held, kill: kill}
		if compacted, err := New(killed, held.logs, fixedClock()).Compact(ctx, compaction); compacted || !errors.Is(err, errKilled) {
			if !compacted || err != nil {
				t.Fatalf("kill %d: the compaction = %v (%v), want it killed", kill, compacted, err)
			}
		}
		next := New(held, held.logs, fixedClock())
		index, err := next.Index(ctx)
		if err != nil {
			t.Fatalf("kill %d: the index reads %v", kill, err)
		}
		switch {
		case index.Current != "":
			if index.Current != secondDestroy {
				t.Fatalf("kill %d: an uncommitted compaction left the index naming %q", kill, index.Current)
			}
			if compacted, err := next.Compact(ctx, compaction); err != nil || !compacted {
				t.Fatalf("kill %d: the compaction run again = %v (%v)", kill, compacted, err)
			}
		default:
			if _, _, err := next.Summary(ctx); err != nil {
				t.Fatalf("kill %d: the committed summary reads %v", kill, err)
			}
			for _, id := range []string{secondApply, secondDestroy} {
				if started, err := next.Started(ctx, id); err != nil || started {
					t.Fatalf("kill %d: the retired %s reads started %v (%v)", kill, id, started, err)
				}
			}
			if _, err := next.Reclaim(ctx); err != nil {
				t.Fatalf("kill %d: the reclaim that finishes the compaction = %v", kill, err)
			}
		}
		if !maps.EqualFunc(held.files, uninterrupted.files, slices.Equal) || !maps.Equal(held.directories, uninterrupted.directories) {
			t.Fatalf("kill %d: the converged area holds %q, want %q", kill, slices.Sorted(maps.Keys(held.files)), slices.Sorted(maps.Keys(uninterrupted.files)))
		}
	}
}
