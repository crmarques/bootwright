//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

const (
	selectionHistoryDir = "selection-history"
	maxSelectionReceipt = 1024
)

type candidateSelection struct {
	revision             string
	summary              contexts.SelectionSummary
	requestedEnvironment string
	recordedEnvironment  string
}

type selectionReceipt struct {
	Version        int                       `json:"version"`
	Incarnation    string                    `json:"incarnation"`
	OwnershipID    string                    `json:"ownershipId"`
	Sequence       int                       `json:"sequence"`
	Previous       string                    `json:"previous"`
	Revision       string                    `json:"revision"`
	PreviousDigest string                    `json:"previousDigest"`
	Recorded       string                    `json:"recorded"`
	Summary        contexts.SelectionSummary `json:"summary"`
}

func selectionFilename(sequence int) string {
	return fmt.Sprintf("selection-%04d.json", sequence)
}

func selectionSequenceOf(name string) (int, bool) {
	digits, prefixed := strings.CutPrefix(name, "selection-")
	digits, suffixed := strings.CutSuffix(digits, ".json")
	if !prefixed || !suffixed || len(digits) > len(strconv.Itoa(maxSelectionSequence)) {
		return 0, false
	}
	sequence, err := strconv.Atoi(digits)
	return sequence, err == nil && sequence > 0 && sequence <= maxSelectionSequence && selectionFilename(sequence) == name
}

func validSelectionFilename(name string) bool {
	_, valid := selectionSequenceOf(name)
	return valid
}

func (t *transaction) SelectedInputs(ctx context.Context, name string) (desiredstate.Sources, error) {
	if err := t.available(ctx); err != nil {
		return desiredstate.Sources{}, err
	}
	if err := t.undamaged(name); err != nil {
		return desiredstate.Sources{}, err
	}
	record, err := t.record(name)
	if err != nil {
		return desiredstate.Sources{}, err
	}
	return readSnapshot(ctx, t.root, record)
}

func (t *transaction) checkSelectionCapacity(ctx context.Context, dir *directory, prior contexts.Record) error {
	if prior.SelectionSequence >= maxSelectionSequence {
		return contexts.StateErrorWithRemediation("context "+prior.Name+" has reached its desired selection history limit",
			"inspect bootwright status --context "+prior.Name+" --history; no apply or destroy frees a selection. "+t.selectionExit(ctx, dir, prior.Name))
	}
	if prior.SelectionSequence == 0 {
		return selectedBeforeHistory(prior)
	}
	return proveSelectionHead(ctx, dir, prior)
}

func (t *transaction) selectionExit(ctx context.Context, dir *directory, name string) string {
	data, loaded := t.evidence[name]
	if !loaded {
		data, _ = readMutation(ctx, dir)
	}
	recreate := "bootwright context init --name " + name + " from its original configuration and input"
	deletion := "bootwright context delete --name " + name + " --purge"
	evidence, readable := reconciliation.ReadEvidence(data)
	switch {
	case !readable:
		return "Abandon the context with " + deletion + " --allow-orphans, which cannot list what it may still own, then create it again under another name with bootwright context init --name <new-name> from its original configuration and input; " +
			"remove the abandoned objects by hand and never use " + name + " for a context again, on this controller or on another that shares a provider host, because that name reads them as its own"
	case evidence != reconciliation.PristineEvidence():
		return "Take back what the context owns with bootwright destroy --context " + name + ", which frees no selection, then delete the context with " + deletion + ", then create it again with " + recreate
	}
	return "Delete the context with " + deletion + ", then create it again with " + recreate
}

func proveSelectionHead(ctx context.Context, dir *directory, record contexts.Record) error {
	born, err := incarnation(record, dir)
	if err != nil {
		return err
	}
	input, err := kernel.OpenDirectory(dir, "desired-state")
	if err != nil {
		return err
	}
	defer input.File.Close()
	history, err := kernel.OpenDirectory(input, selectionHistoryDir)
	if err != nil {
		return damagedSelectionHistory(record.Name, record.SelectionSequence)
	}
	defer history.File.Close()
	_, err = readSelectionReceipt(ctx, history, record, born, record.SelectionSequence, record.Revision, record.SelectionDigest)
	return err
}

func (t *transaction) proveSelectionReceipts(ctx context.Context, registry contexts.Registry) error {
	if len(t.candidateSelections) == 0 {
		return nil
	}
	for _, next := range registry.Contexts {
		if _, changed := t.candidateSelections[next.Name]; !changed {
			continue
		}
		prior, err := t.record(next.Name)
		if err != nil {
			return err
		}
		if next.SelectionSequence == prior.SelectionSequence {
			continue
		}
		dir := t.leases[next.Name]
		if err := dir.Verify(); err != nil {
			return err
		}
		current, err := readMutation(ctx, dir)
		if err != nil || !bytes.Equal(current, t.evidence[next.Name]) {
			return state("context mutation evidence changed before selection publication")
		}
		if prior.SelectionSequence > 0 {
			if err := proveSelectionHead(ctx, dir, prior); err != nil {
				return err
			}
		}
		if err := proveSelectionHead(ctx, dir, next); err != nil {
			return err
		}
	}
	return nil
}

func (t *transaction) recordSelections(ctx context.Context, registry *contexts.Registry) error {
	if len(t.candidateSelections) == 0 {
		for i, record := range registry.Contexts {
			if record.Revision != t.registry.Contexts[i].Revision {
				return state("selected revision was not frozen by this transaction")
			}
		}
		return nil
	}
	if err := t.syncIntent(ctx); err != nil {
		return err
	}
	for i := range registry.Contexts {
		prior, next := t.registry.Contexts[i], &registry.Contexts[i]
		if next.Revision == prior.Revision {
			continue
		}
		candidate, found := t.candidateSelections[next.Name]
		if !found || candidate.revision != next.Revision {
			return state("selected revision was not frozen by this transaction")
		}
		hash, err := t.writeSelectionReceipt(ctx, t.leases[next.Name], prior, candidate)
		if err != nil {
			return err
		}
		next.SelectionSequence = prior.SelectionSequence + 1
		next.SelectionDigest = hash
		if retainedSelections(*next) >= contexts.MaxSelectionReceipts {
			next.SelectionBase = next.SelectionSequence - selectionWindow + 1
		}
	}
	return nil
}

func (t *transaction) writeSelectionReceipt(ctx context.Context, dir *directory, prior contexts.Record, candidate candidateSelection) (string, error) {
	born, err := incarnation(prior, dir)
	if err != nil {
		return "", err
	}
	input, err := kernel.OpenDirectory(dir, "desired-state")
	if err != nil {
		return "", err
	}
	defer input.File.Close()
	history, err := t.store.ensureDirectory(ctx, input, selectionHistoryDir)
	if err != nil {
		return "", err
	}
	defer history.File.Close()

	receipt := selectionReceipt{Version: SelectionReceiptVersion, Incarnation: born, OwnershipID: prior.OwnershipID, Sequence: prior.SelectionSequence + 1,
		Previous: prior.Revision, Revision: candidate.revision, PreviousDigest: prior.SelectionDigest,
		Recorded: t.store.options.Clock().UTC().Format(time.RFC3339Nano), Summary: candidate.summary}
	name := selectionFilename(receipt.Sequence)
	data, err := encodeRecord(receipt, maxSelectionReceipt)
	if err != nil {
		return "", err
	}
	if err := t.pruneSelectionReceipts(ctx, dir, history, prior); err != nil {
		return "", err
	}
	if err := removeUnpublishedReceipt(ctx, history, name, prior.OwnershipID); err != nil {
		return "", err
	}
	if err := t.store.writeExclusive(ctx, history, name, data); err != nil {
		return "", err
	}
	hash := digest(data)
	_, err = readSelectionReceipt(ctx, history, prior, born, receipt.Sequence, candidate.revision, hash)
	return hash, err
}

func (t *transaction) pruneSelectionReceipts(ctx context.Context, owner, history *directory, record contexts.Record) error {
	if record.SelectionBase == 0 {
		return nil
	}
	names, err := kernel.DirectoryNames(history, contexts.MaxSelectionReceipts+1)
	if err != nil {
		return err
	}
	stale := []int{}
	for _, name := range names {
		sequence, valid := selectionSequenceOf(name)
		if !valid {
			return damagedSelectionHistory(record.Name, record.SelectionSequence)
		}
		if sequence < record.SelectionBase {
			stale = append(stale, sequence)
		}
	}
	slices.Sort(stale)
	for _, sequence := range stale {
		if err := t.store.checkpoint(ctx, checkpointBeforeSelectionReceiptPrune); err != nil {
			return err
		}
		if err := t.verifyRevisionCollection(ctx, owner, record.Name); err != nil {
			return err
		}
		name := selectionFilename(sequence)
		_, info, err := readBoundedIdentity(ctx, history, name, maxSelectionReceipt, true)
		if err != nil || info.Mode&0777 != 0600 || info.Dev != history.Identity.Dev {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return damagedSelectionHistory(record.Name, sequence)
		}
		if err := unlinkVerified(history, name, info, false); err != nil {
			return err
		}
	}
	if len(stale) == 0 {
		return nil
	}
	return t.store.syncDirectory(ctx, history)
}

func (t *transaction) prunePublishedSelections(ctx context.Context, record contexts.Record) error {
	dir, held := t.leases[record.Name]
	if !held || record.SelectionBase == 0 || record.Mode == contexts.Deleting {
		return nil
	}
	input, err := kernel.OpenDirectory(dir, "desired-state")
	if err != nil {
		return err
	}
	defer input.File.Close()
	history, err := kernel.OpenDirectory(input, selectionHistoryDir)
	if err != nil {
		return damagedSelectionHistory(record.Name, record.SelectionSequence)
	}
	defer history.File.Close()
	return t.pruneSelectionReceipts(ctx, dir, history, record)
}

func removeUnpublishedReceipt(ctx context.Context, dir *directory, name, owner string) error {
	data, info, err := readBoundedIdentity(ctx, dir, name, maxSelectionReceipt, true)
	if errors.Is(err, syscall.ENOENT) {
		return nil
	}
	if canceled := ctx.Err(); canceled != nil {
		return canceled
	}
	if err != nil || info.Mode&0777 != 0600 || info.Dev != dir.Identity.Dev {
		return state("unpublished desired selection receipt is unsafe")
	}
	var receipt selectionReceipt
	if decodeRecord(data, maxSelectionReceipt, &receipt) == nil && receipt.OwnershipID != owner {
		return state("unpublished desired selection receipt belongs to another context owner")
	}
	return unlinkVerified(dir, name, info, false)
}

func readSelectionReceipt(ctx context.Context, dir *directory, record contexts.Record, born string, sequence int, revision, hash string) (selectionReceipt, error) {
	var receipt selectionReceipt
	data, err := readBounded(ctx, dir, selectionFilename(sequence), maxSelectionReceipt, true)
	if err == nil && digest(data) == hash && decodeRecord(data, maxSelectionReceipt, &receipt) == nil &&
		validSelectionReceipt(receipt, born, record.OwnershipID, sequence, revision) {
		return receipt, nil
	}
	if ctx.Err() != nil {
		return selectionReceipt{}, ctx.Err()
	}
	return selectionReceipt{}, damagedSelectionHistory(record.Name, sequence)
}

func validSelectionReceipt(receipt selectionReceipt, born, owner string, sequence int, revision string) bool {
	if receipt.Version != SelectionReceiptVersion || receipt.Incarnation != born || receipt.OwnershipID != owner ||
		!identifier(owner, "ctx-") || receipt.Sequence != sequence ||
		receipt.Revision != revision || !revisionIdentifier(receipt.Revision) || receipt.Previous == revision ||
		receipt.Previous != "" && !revisionIdentifier(receipt.Previous) ||
		!receipt.Summary.Compared && receipt.Summary.NetworkDescriptionsReplaced != 0 {
		return false
	}
	if sequence == 1 && (receipt.Previous != "" || receipt.PreviousDigest != "" || receipt.Summary.Compared) || sequence > 1 && (receipt.Previous == "" || !validSelectionDigest(receipt.PreviousDigest)) {
		return false
	}
	recorded, err := time.Parse(time.RFC3339Nano, receipt.Recorded)
	return err == nil && recorded.UTC().Format(time.RFC3339Nano) == receipt.Recorded
}

func damagedSelectionHistory(name string, sequence int) error {
	return contexts.StateErrorWithRemediation(fmt.Sprintf("context %s cannot verify desired selection receipt %d", name, sequence),
		restoreStoreRemediation)
}

func selectionCursor(record contexts.Record, born string, position int) string {
	ordinal := strconv.Itoa(position)
	return ordinal + "." + digest([]byte(born+"\n"+record.Revision+"\n"+record.SelectionDigest+"\n"+ordinal))
}

func selectionPageStart(record contexts.Record, born, cursor string) (int, error) {
	if cursor == "" {
		return record.SelectionSequence, nil
	}
	if len(cursor) <= 69 {
		positionText, _, _ := strings.Cut(cursor, ".")
		position, err := strconv.Atoi(positionText)
		if err == nil && position >= selectionBase(record) && position < record.SelectionSequence && cursor == selectionCursor(record, born, position) {
			return position, nil
		}
	}
	return 0, contexts.StateErrorWithRemediation("desired selection history cursor is invalid or its selection has changed",
		"restart bootwright status --context "+record.Name+" --history without a cursor")
}

func readSelectionPage(ctx context.Context, dir *directory, record contexts.Record, born, cursor string) (contexts.SelectionHistory, error) {
	result := contexts.SelectionHistory{Used: retainedSelections(record), Receipts: []contexts.SelectionReceipt{}}
	start, err := selectionPageStart(record, born, cursor)
	if err != nil || start == 0 {
		return result, err
	}
	input, err := kernel.OpenDirectory(dir, "desired-state")
	if err != nil {
		return result, err
	}
	defer input.File.Close()
	history, err := kernel.OpenDirectory(input, selectionHistoryDir)
	if err != nil {
		return result, damagedSelectionHistory(record.Name, record.SelectionSequence)
	}
	defer history.File.Close()

	revision, hash := record.Revision, record.SelectionDigest
	last := max(selectionBase(record), start-contexts.SelectionPageSize+1)
	for sequence := record.SelectionSequence; sequence >= last; sequence-- {
		receipt, err := readSelectionReceipt(ctx, history, record, born, sequence, revision, hash)
		if err != nil {
			return result, err
		}
		if sequence <= start {
			result.Receipts = append(result.Receipts, contexts.SelectionReceipt{Sequence: sequence,
				Previous: receipt.Previous, Revision: receipt.Revision, Recorded: receipt.Recorded, Summary: receipt.Summary})
		}
		revision, hash = receipt.Previous, receipt.PreviousDigest
	}
	if last > selectionBase(record) {
		result.Next = selectionCursor(record, born, last-1)
	}
	return result, nil
}

func (s *Store) ReadHistory(ctx context.Context, name, cursor string, callback func(lifecycle.ContextIdentity, contexts.SelectionHistory, operationstore.Area, lifecycle.JournalRead) error) error {
	if !contextName(name) || callback == nil {
		return state("history inspection requires a context name and reader")
	}
	return s.withRead(ctx, syscall.LOCK_SH, readScope{absent: contexts.AbsentContext(name), registered: true, name: name}, func(root *directory, registry contexts.Registry) error {
		record, err := readyLifecycleRecord(registry, name)
		if err != nil {
			return err
		}
		container, dir, err := openContext(root, record)
		if err != nil {
			return safeError(err)
		}
		defer container.File.Close()
		defer dir.File.Close()
		born, err := incarnation(record, dir)
		if err != nil {
			return err
		}
		selections, err := readSelectionPage(ctx, dir, record, born, cursor)
		if err != nil {
			return safeError(err)
		}
		active := true
		defer func() { active = false }()
		area := &operationArea{store: s, subtree: "operations", context: dir, name: name, owner: record.OwnershipID, active: func() bool { return active }, readOnly: true}
		identity := lifecycle.ContextIdentity{Name: name, OwnershipID: record.OwnershipID, Revision: record.Revision, Mode: string(record.Mode), Incarnation: born}
		journal := func(ctx context.Context, read func(operationstore.Area) error) error {
			return withJournal(ctx, area, false, read)
		}
		return safeError(callback(identity, selections, area, journal))
	})
}
