package operationstore

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	HistorySummaryVersion = 1
	MaxSummaryBytes       = 1 << 20
	MaxLingering          = 1024
	summaryPrefix         = "history-summary-"
	summarySuffix         = ".json"
	maxCompactedDepth     = 3
)

type HistorySummary struct {
	Version     int            `json:"version"`
	OwnershipID string         `json:"ownershipId"`
	Cycles      int            `json:"cycles"`
	Operations  int            `json:"operations"`
	Invocations int            `json:"invocations"`
	Since       string         `json:"since"`
	Through     SummaryThrough `json:"through"`
	Compacted   []string       `json:"compacted"`
	Ledger      string         `json:"ledger,omitempty"`
	Lingering   []Lingering    `json:"lingering"`
}

type SummaryThrough struct {
	Operation string `json:"operation"`
	Revision  string `json:"revision"`
	Updated   string `json:"updated"`
}

type Lingering struct {
	Operation string              `json:"operation"`
	Block     string              `json:"block"`
	Kind      string              `json:"kind,omitempty"`
	Object    string              `json:"object,omitempty"`
	Life      reconciliation.Life `json:"life"`
}

type Compaction struct {
	Through   string
	Lingering []Lingering
}

func summaryPath(digest string) string { return summaryPrefix + digest + summarySuffix }

func summaryDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func summaryName(name string) (string, bool) {
	digest, found := strings.CutPrefix(name, summaryPrefix)
	digest, suffixed := strings.CutSuffix(digest, summarySuffix)
	return digest, found && suffixed && validDigest(digest)
}

func lingeringKey(item Lingering) string {
	return item.Block + "\x00" + item.Kind + "\x00" + item.Object
}

func validLingering(item Lingering) bool {
	return reconciliation.ValidOperationID(item.Operation) && reconciliation.ValidSegment(item.Block) &&
		len(item.Kind) <= maxIdentifier && len(item.Object) <= maxIdentifier &&
		slices.Contains([]reconciliation.Life{reconciliation.LifeRetained, reconciliation.LifeLeaving, reconciliation.LifeAbandoned}, item.Life)
}

func validateSummary(summary HistorySummary, owner string) error {
	switch {
	case summary.Version != HistorySummaryVersion:
		return recordError("history summary version is unsupported")
	case summary.OwnershipID != owner:
		return errors.Join(ErrForeignOwner, recordError("history summary belongs to another context owner"))
	case summary.Cycles < 1 || summary.Operations < len(summary.Compacted) || summary.Invocations < 0:
		return recordError("history summary counts are invalid")
	case len(summary.Compacted) == 0 || len(summary.Compacted) > MaxOperations || !slices.IsSorted(summary.Compacted) ||
		len(slices.Compact(slices.Clone(summary.Compacted))) != len(summary.Compacted):
		return recordError("history summary names no bounded sorted set of operations")
	case !slices.Contains(summary.Compacted, summary.Through.Operation) || !reconciliation.ValidInputRevision(summary.Through.Revision):
		return recordError("history summary names no whole destroy it was taken over")
	case summary.Ledger != "" && !validDigest(summary.Ledger):
		return recordError("history summary names an invalid invocation ledger digest")
	case len(summary.Lingering) > MaxLingering:
		return recordError("history summary exceeds its lingering holding bound")
	}
	for _, id := range summary.Compacted {
		if !reconciliation.ValidOperationID(id) {
			return recordError("history summary names an invalid operation")
		}
	}
	for index, item := range summary.Lingering {
		if !validLingering(item) || index > 0 && lingeringKey(summary.Lingering[index-1]) >= lingeringKey(item) {
			return recordError("history summary names an invalid or unsorted lingering holding")
		}
	}
	return validateTimestamps(summary.Since, summary.Through.Updated)
}

func (s *Store) Summary(ctx context.Context) (HistorySummary, bool, error) {
	index, err := s.Index(ctx)
	if err != nil || index.Summary == "" {
		return HistorySummary{}, false, err
	}
	summary, err := s.readSummary(ctx, index.Summary)
	return summary, err == nil, err
}

func (s *Store) readSummary(ctx context.Context, digest string) (HistorySummary, error) {
	data, found, err := s.area.Read(ctx, summaryPath(digest), MaxSummaryBytes)
	if err != nil {
		return HistorySummary{}, err
	}
	if !found {
		return HistorySummary{}, operationsRecordMissing.Fail("the index names a history summary that has no durable record", "")
	}
	if summaryDigest(data) != digest {
		return HistorySummary{}, RecordsDamaged.Fail("the history summary does not hold the digest its index names", "")
	}
	var summary HistorySummary
	if err := decodeUnder(data, MaxSummaryBytes, &summary, s.running); err != nil {
		return HistorySummary{}, err
	}
	if err := validateSummary(summary, s.area.ContextOwnershipID()); err != nil {
		return HistorySummary{}, err
	}
	return summary, nil
}

func (s *Store) retired(ctx context.Context, id string) (bool, error) {
	index, err := s.Index(ctx)
	if err != nil || index.Summary == "" || id == index.Current {
		return false, err
	}
	summary, err := s.readSummary(ctx, index.Summary)
	if err != nil {
		return false, err
	}
	_, found := slices.BinarySearch(summary.Compacted, id)
	return found, nil
}

func (s *Store) Compact(ctx context.Context, compaction Compaction) (bool, error) {
	index, err := s.Index(ctx)
	if err != nil || index.Current == "" || index.Current != compaction.Through {
		return false, err
	}
	expected, _ := s.expectation(indexPath)
	summary, kept, err := s.summarize(ctx, index, compaction)
	if err != nil || kept {
		return false, err
	}
	data, err := encode(summary, MaxSummaryBytes)
	if err != nil {
		return false, nil
	}
	digest := summaryDigest(data)
	if err := s.writeSummary(ctx, digest, data); err != nil {
		return false, err
	}
	next, err := encode(Index{Version: IndexVersion, Summary: digest}, MaxIndexBytes)
	if err != nil {
		return false, err
	}
	if err := s.area.Replace(ctx, indexPath, next, expected); err != nil {
		return false, err
	}
	s.remember(indexPath, slices.Clone(next))
	_ = s.finishCompaction(ctx)
	return true, nil
}

func (s *Store) summarize(ctx context.Context, index Index, compaction Compaction) (HistorySummary, bool, error) {
	through, err := s.ReadOperation(ctx, index.Current)
	if err != nil {
		return HistorySummary{}, false, err
	}
	if through.Verb != reconciliation.Destroy || through.State != reconciliation.OperationDone || through.Stage != nil || through.LogFault {
		return HistorySummary{}, true, nil
	}
	linked, err := s.linkedFrom(ctx, index.Current)
	if err != nil || linked == nil {
		return HistorySummary{}, true, err
	}
	claimed, err := s.Claimed(ctx)
	if err != nil {
		return HistorySummary{}, false, err
	}
	compacted := slices.Sorted(maps.Keys(linked))
	if !slices.Equal(claimed, compacted) || len(compacted) > MaxOperations {
		return HistorySummary{}, true, nil
	}
	summary := HistorySummary{Version: HistorySummaryVersion, OwnershipID: s.area.ContextOwnershipID(), Cycles: 1, Compacted: compacted, Lingering: []Lingering{},
		Through: SummaryThrough{Operation: through.ID, Revision: through.Revision, Updated: through.Updated}, Since: through.Created}
	for _, id := range compacted {
		operation, err := s.ReadOperation(ctx, id)
		if err != nil {
			return HistorySummary{}, false, err
		}
		suspended, err := s.area.Entries(ctx, path.Join(id, suspensionsDirectory))
		if err != nil || len(suspended) != 0 {
			return HistorySummary{}, true, err
		}
		summary.Since = min(summary.Since, operation.Created)
	}
	if index.Summary != "" {
		previous, err := s.readSummary(ctx, index.Summary)
		if err != nil {
			return HistorySummary{}, false, err
		}
		summary.Cycles, summary.Since = previous.Cycles+1, min(summary.Since, previous.Since)
		summary.Operations, summary.Invocations, summary.Lingering = previous.Operations, previous.Invocations, previous.Lingering
	}
	summary.Operations += len(compacted)
	if summary.Ledger, summary.Invocations, err = s.retiredLedger(ctx, summary.Invocations); err != nil {
		return HistorySummary{}, false, err
	}
	lingering, kept := mergeLingering(summary.Lingering, compaction.Lingering, through.ID)
	summary.Lingering = lingering
	return summary, kept, nil
}

func (s *Store) retiredLedger(ctx context.Context, counted int) (string, int, error) {
	history, data, err := s.readInvocations(ctx)
	if err != nil || len(history.Receipts) == 0 {
		return "", counted, err
	}
	return summaryDigest(data), counted + len(history.Receipts), nil
}

func mergeLingering(previous, added []Lingering, through string) ([]Lingering, bool) {
	merged := map[string]Lingering{}
	for _, item := range previous {
		merged[lingeringKey(item)] = item
	}
	for _, item := range added {
		if item.Operation == "" {
			item.Operation = through
		}
		if !validLingering(item) {
			return nil, true
		}
		merged[lingeringKey(item)] = item
	}
	if len(merged) > MaxLingering {
		return nil, true
	}
	items := slices.Collect(maps.Values(merged))
	slices.SortFunc(items, func(x, y Lingering) int { return cmp.Compare(lingeringKey(x), lingeringKey(y)) })
	return items, false
}

func (s *Store) writeSummary(ctx context.Context, digest string, data []byte) error {
	held, found, err := s.area.Read(ctx, summaryPath(digest), MaxSummaryBytes)
	switch {
	case err != nil:
		return err
	case found && string(held) == string(data):
		return nil
	case found:
		return RecordsDamaged.Fail("a history summary does not hold the digest its name carries", "")
	}
	return s.area.WriteExclusive(ctx, summaryPath(digest), data)
}

func (s *Store) finishCompaction(ctx context.Context) error {
	index, err := s.Index(ctx)
	if err != nil {
		return err
	}
	entries, err := s.area.Entries(ctx, "")
	if err != nil {
		return err
	}
	if err := s.removeStraySummaries(ctx, index, entries); err != nil || index.Summary == "" {
		return err
	}
	summary, err := s.readSummary(ctx, index.Summary)
	if err != nil {
		return err
	}
	linked, err := s.linkedFrom(ctx, index.Current)
	if err != nil || linked == nil {
		return err
	}
	for _, id := range summary.Compacted {
		present := slices.ContainsFunc(entries, func(entry Entry) bool { return entry.Directory && entry.Name == id })
		if !present || linked[id] {
			continue
		}
		if err := s.removeTree(ctx, id, 0); err != nil {
			return err
		}
	}
	if err := s.removeRetiredLedger(ctx, summary); err != nil {
		return err
	}
	if retention, retains := s.logs.(LogRetention); retains {
		retired := slices.DeleteFunc(slices.Clone(summary.Compacted), func(id string) bool {
			return linked[id] || index.Current == "" && id == summary.Through.Operation
		})
		retention.Release(ctx, retired)
	}
	return nil
}

func (s *Store) removeStraySummaries(ctx context.Context, index Index, entries []Entry) error {
	for _, entry := range entries {
		digest, named := summaryName(entry.Name)
		if entry.Directory || !named || digest == index.Summary {
			continue
		}
		data, found, err := s.area.Read(ctx, entry.Name, MaxSummaryBytes)
		if err != nil {
			return err
		}
		if !found || summaryDigest(data) != digest {
			continue
		}
		if err := s.area.RemoveRecord(ctx, entry.Name, data); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) removeRetiredLedger(ctx context.Context, summary HistorySummary) error {
	if summary.Ledger == "" {
		return nil
	}
	data, found, err := s.area.Read(ctx, ApplyInvocationRecordPath, MaxInvocationHistoryBytes)
	if err != nil || !found || summaryDigest(data) != summary.Ledger {
		return err
	}
	return s.area.RemoveRecord(ctx, ApplyInvocationRecordPath, data)
}

func (s *Store) removeTree(ctx context.Context, target string, depth int) error {
	entries, err := s.area.Entries(ctx, target)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		child := path.Join(target, entry.Name)
		if !entry.Directory {
			data, found, err := s.area.Read(ctx, child, MaxPlanBytes)
			if err != nil {
				return err
			}
			if found {
				if err := s.area.RemoveRecord(ctx, child, data); err != nil {
					return err
				}
			}
			continue
		}
		if depth+1 >= maxCompactedDepth {
			return recordError("a retired operation directory holds more than its records")
		}
		if err := s.removeTree(ctx, child, depth+1); err != nil {
			return err
		}
	}
	return s.area.RemoveDirectory(ctx, target)
}
