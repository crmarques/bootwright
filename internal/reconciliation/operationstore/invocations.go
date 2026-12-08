package operationstore

import (
	"context"
	"errors"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const MaxApplyInvocations = 256

const InvocationLedgerVersion = 1

const MaxInvocationReceipts = MaxInvocationHistoryBytes / 512

const (
	ApplyInvocationRecordPath = "apply-invocations.json"
	MaxInvocationHistoryBytes = 2 << 20
)

type InvocationOutcome uint8

// Each outcome uses one digit on disk. Closing a receipt also replaces its
// timestamp with one of the same size, so it needs no new storage capacity.
const (
	InvocationOpen InvocationOutcome = iota
	InvocationSucceeded
	InvocationPaused
	InvocationFailed
	InvocationCanceled
	InvocationUnknown
)

func (o InvocationOutcome) String() string {
	return [...]string{"outcome-unrecorded", "succeeded", "paused", "failed", "canceled", "unknown"}[o]
}

// ApplyInvocation records one authorized call. Operation registration and
// attempts carry the sequence. Continued names an already published operation
// whose continuation this call was admitted to attempt.
type ApplyInvocation struct {
	Sequence    int                              `json:"sequence"`
	OwnershipID string                           `json:"ownershipId"`
	Revision    string                           `json:"revision"`
	EntryPoint  string                           `json:"entryPoint"`
	Stages      reconciliation.StageSelection    `json:"stages,omitempty"`
	Until       string                           `json:"until,omitempty"`
	Clusters    []string                         `json:"clusters,omitempty"`
	Machines    []string                         `json:"machines,omitempty"`
	Preparation *reconciliation.PreparationScope `json:"preparation,omitempty"`
	Continued   []string                         `json:"continued,omitempty"`
	Renewals    int                              `json:"renewals"`
	Outcome     InvocationOutcome                `json:"outcome"`
	Started     string                           `json:"started"`
	Recorded    string                           `json:"recorded"`
}

type invocationHistory struct {
	Version  int               `json:"version"`
	Summary  string            `json:"summary,omitempty"`
	Receipts []ApplyInvocation `json:"receipts"`
}

type applyInvocationKey struct{}

func WithApplyInvocation(ctx context.Context, sequence int) context.Context {
	return context.WithValue(ctx, applyInvocationKey{}, sequence)
}

func applyInvocationFrom(ctx context.Context) int {
	sequence, _ := ctx.Value(applyInvocationKey{}).(int)
	return sequence
}

func (s *Store) readInvocations(ctx context.Context) (invocationHistory, []byte, error) {
	index, err := s.Index(ctx)
	if err != nil {
		return invocationHistory{}, nil, err
	}
	fresh := invocationHistory{Version: InvocationLedgerVersion, Summary: index.Summary, Receipts: []ApplyInvocation{}}
	var summary HistorySummary
	if index.Summary != "" {
		summary, err = s.readSummary(ctx, index.Summary)
		if err != nil {
			return invocationHistory{}, nil, err
		}
	}
	data, found, err := s.area.Read(ctx, ApplyInvocationRecordPath, MaxInvocationHistoryBytes)
	if err != nil {
		return invocationHistory{}, nil, err
	}
	if !found {
		return fresh, nil, nil
	}
	if summary.Ledger != "" && summaryDigest(data) == summary.Ledger {
		return fresh, data, nil
	}
	var history invocationHistory
	if err := decodeUnder(data, MaxInvocationHistoryBytes, &history, s.running); err != nil {
		return invocationHistory{}, nil, err
	}
	if history.Version != InvocationLedgerVersion || len(history.Receipts) == 0 || len(history.Receipts) > MaxInvocationReceipts {
		return invocationHistory{}, nil, recordError("apply invocation history has an invalid header")
	}
	if history.Summary != index.Summary {
		return invocationHistory{}, nil, recordError("apply invocation history does not match the indexed summary")
	}
	for i, receipt := range history.Receipts {
		if receipt.OwnershipID != s.area.ContextOwnershipID() {
			return invocationHistory{}, nil, recordError("apply invocation history belongs to another context owner")
		}
		if err := validateInvocation(receipt, i+1); err != nil {
			return invocationHistory{}, nil, err
		}
	}
	return history, data, nil
}

func validateInvocation(receipt ApplyInvocation, sequence int) error {
	if receipt.Sequence != sequence || receipt.Outcome > InvocationUnknown || receipt.Renewals < 0 || receipt.Renewals > MaxProofRenewals ||
		!reconciliation.ValidContextOwnershipID(receipt.OwnershipID) ||
		!reconciliation.ValidInputRevision(receipt.Revision) ||
		(receipt.EntryPoint != "apply" && receipt.EntryPoint != "prepare") ||
		(receipt.Outcome == InvocationOpen && receipt.Started != receipt.Recorded) {
		return recordError("apply invocation history contains an invalid receipt")
	}
	if err := validateTimestamps(receipt.Started, receipt.Recorded); err != nil {
		return err
	}
	selection, err := reconciliation.ParseSelection(receipt.Stages.Names(), receipt.Until)
	if err != nil || !slices.Equal(selection.Stages, receipt.Stages) ||
		(receipt.Until != "" && !reconciliation.ValidUntilTarget(receipt.Until)) {
		return recordError("apply invocation history contains an invalid stage or add-on selection")
	}
	selection, err = selection.WithTargets(receipt.Clusters, receipt.Machines)
	if err != nil || !slices.Equal(selection.Clusters, receipt.Clusters) || !slices.Equal(selection.Machines, receipt.Machines) {
		return recordError("apply invocation history contains invalid targets")
	}
	if (receipt.EntryPoint == "prepare") != (receipt.Preparation != nil) {
		return recordError("apply invocation history contains an invalid preparation purpose")
	}
	if receipt.Preparation != nil {
		if err := receipt.Preparation.Validate(); err != nil {
			return recordError("apply invocation history contains an invalid preparation scope")
		}
	}
	if len(receipt.Continued) > 2 {
		return recordError("apply invocation history contains too many continuation phases")
	}
	for i, id := range receipt.Continued {
		if !reconciliation.ValidOperationID(id) || slices.Contains(receipt.Continued[:i], id) {
			return recordError("apply invocation history contains an invalid continuation")
		}
	}
	return nil
}

func (s *Store) ApplyInvocations(ctx context.Context) ([]ApplyInvocation, error) {
	history, _, err := s.readInvocations(ctx)
	return history.Receipts, err
}

// AdmitApplyInvocation runs under the same lease as the preparation claim,
// or the continuation proof. It budgets for the receipt and the plan before
// either takes space that removal needs.
func (s *Store) AdmitApplyInvocation(ctx context.Context, receipt ApplyInvocation, operation Operation, plan reconciliation.Plan, fresh bool) (int, error) {
	owner := s.area.ContextOwnershipID()
	if !reconciliation.ValidContextOwnershipID(owner) || receipt.OwnershipID != "" && receipt.OwnershipID != owner {
		return 0, defectError("apply invocation has no matching context ownership identity")
	}
	receipt.OwnershipID = owner
	history, expected, err := s.readInvocations(ctx)
	if err != nil {
		return 0, err
	}
	if expected == nil {
		index, err := s.Index(ctx)
		if err != nil {
			return 0, err
		}
		if index.Current != "" {
			return 0, recordError("a published operation refers to missing invocation history")
		}
	}
	sequence := receipt.Sequence
	if sequence == 0 {
		if err := checkLedger(history, fresh); err != nil {
			return 0, err
		}
		started, err := s.now()
		if err != nil {
			return 0, err
		}
		if err := nextReceipt(&history, receipt, started, fresh); err != nil {
			return 0, err
		}
		sequence = len(history.Receipts)
	}
	if sequence > len(history.Receipts) || sequence < 1 {
		return 0, recordError("apply invocation history lost the active receipt")
	}
	active := &history.Receipts[sequence-1]
	if active.Revision != receipt.Revision || active.Outcome != InvocationOpen {
		return 0, recordError("apply invocation history contradicts the active receipt")
	}
	if !fresh && !slices.Contains(active.Continued, operation.ID) {
		active.Continued = append(active.Continued, operation.ID)
	}
	if err := validateInvocation(*active, sequence); err != nil {
		return 0, err
	}
	data, err := encodeLedger(history)
	if err != nil {
		return 0, err
	}
	entries := 0
	if expected == nil {
		entries = 1
	}
	added := len(data) - len(expected)
	if fresh {
		claimed, err := s.Claimed(ctx)
		if err != nil {
			return 0, err
		}
		if err := admitOperations(len(claimed), plan); err != nil {
			return 0, err
		}
		registration, err := ClaimRegistrationBytes(plan)
		if err != nil {
			return 0, err
		}
		if err := s.admitWith(ctx, operation, plan, registration, entries, added); err != nil {
			return 0, err
		}
	} else {
		held, size, err := s.area.Usage(ctx)
		if err != nil {
			return 0, err
		}
		pass, err := s.firstRemoval(ctx, operation, plan)
		if err != nil {
			return 0, err
		}
		keptEntries, keptBytes := RemovalOperations*pass.entries, RemovalOperations*pass.bytes
		resolutions, err := s.resolutions(ctx, operation.ID, plan, "")
		if err != nil {
			return 0, err
		}
		if held+entries+keptEntries+resolutions*AttemptEntries > MaxEntries ||
			size+int64(added)+keptBytes+int64(resolutions)*AttemptBytes > MaxBytes {
			return 0, refuseAtTheBound("the operation area keeps its remaining capacity for removal and resolution")
		}
	}
	if added != 0 {
		if err := s.area.Replace(ctx, ApplyInvocationRecordPath, data, expected); err != nil {
			return 0, err
		}
	}
	return sequence, nil
}

func ledgerLimit(fresh bool) int {
	if fresh {
		return MaxApplyInvocations
	}
	return MaxInvocationReceipts
}

func checkLedger(history invocationHistory, fresh bool) error {
	if len(history.Receipts) >= ledgerLimit(fresh) {
		return invocationLimit("the context has retained the maximum number of apply invocations")
	}
	return nil
}

func nextReceipt(history *invocationHistory, receipt ApplyInvocation, started string, fresh bool) error {
	if err := checkLedger(*history, fresh); err != nil {
		return err
	}
	receipt.Sequence, receipt.Started, receipt.Recorded = len(history.Receipts)+1, started, started
	history.Receipts = append(history.Receipts, receipt)
	return nil
}

func encodeLedger(history invocationHistory) ([]byte, error) {
	data, err := encode(history, MaxInvocationHistoryBytes)
	if err != nil {
		return nil, invocationLimit("the context has retained the maximum bytes for apply invocation history")
	}
	return data, nil
}

func (s *Store) ApplyInvocationRoom(ctx context.Context, continued string) (bool, error) {
	history, _, err := s.readInvocations(ctx)
	if err != nil || len(history.Receipts) == 0 {
		return err == nil, err
	}
	fresh := continued == ""
	last := history.Receipts[len(history.Receipts)-1]
	probe := ApplyInvocation{EntryPoint: "apply", Revision: last.Revision, OwnershipID: last.OwnershipID}
	if !fresh {
		probe.Continued = []string{continued}
	}
	err = nextReceipt(&history, probe, history.Receipts[0].Started, fresh)
	if err == nil {
		_, err = encodeLedger(history)
	}
	if AtTheLedger(err) {
		return false, nil
	}
	return err == nil, err
}

type ledgerRefusal struct{ error }

func (r ledgerRefusal) Unwrap() error { return r.error }

func AtTheLedger(err error) bool {
	var refusal ledgerRefusal
	return errors.As(err, &refusal)
}

func invocationLimit(reason string) error {
	return ledgerRefusal{operationsRetentionFull.Fail(reason, "take back what the context owns with destroy, which frees no apply invocation, then delete the context and create it again")}
}

func (s *Store) FinishApplyInvocation(ctx context.Context, sequence int, outcome InvocationOutcome) error {
	s.ledger.Lock()
	defer s.ledger.Unlock()
	history, expected, err := s.readInvocations(ctx)
	if err != nil {
		return err
	}
	if sequence < 1 || sequence > len(history.Receipts) || outcome == InvocationOpen || outcome > InvocationUnknown {
		return defectError("cannot close an invalid apply invocation")
	}
	receipt := &history.Receipts[sequence-1]
	if receipt.Outcome != InvocationOpen {
		return defectError("cannot close an already settled apply invocation")
	}
	receipt.Recorded, err = s.now()
	if err != nil {
		return err
	}
	receipt.Outcome = outcome
	data, err := encode(history, MaxInvocationHistoryBytes)
	if err != nil || len(data) != len(expected) {
		return defectError("an apply invocation outcome must fit its admitted receipt")
	}
	return s.area.Replace(ctx, ApplyInvocationRecordPath, data, expected)
}
