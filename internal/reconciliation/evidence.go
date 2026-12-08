package reconciliation

import (
	"bytes"
	"math"

	"github.com/crmarques/bootwright/internal/canonicaljson"
)

const maxEvidenceBytes = 65536

type MutationOperation string

const (
	MutationNone    MutationOperation = "none"
	MutationPending MutationOperation = "pending"
	MutationFailed  MutationOperation = "failed"
	MutationUnknown MutationOperation = "unknown"
	MutationApplied MutationOperation = "applied"
)

type MutationOwnership string

const (
	OwnershipNone     MutationOwnership = "none"
	OwnershipRetained MutationOwnership = "retained"
)

// Evidence is the state pair of a mutation record: the guard's disposition
// input, the mark of a finalization the next verb owes, and a fresh apply's
// protection before it registers. It never permits lifecycle work.
type Evidence struct {
	Operation MutationOperation
	Ownership MutationOwnership
}

func PristineEvidence() Evidence {
	return Evidence{Operation: MutationNone, Ownership: OwnershipNone}
}

func (e Evidence) Valid() bool {
	switch e.Operation {
	case MutationNone, MutationPending, MutationFailed, MutationUnknown, MutationApplied:
	default:
		return false
	}
	return e.Ownership == OwnershipNone || e.Ownership == OwnershipRetained
}

const MutationRecordVersion = 1

// MutationRecord is the context's mutation record. It names the operation
// whose intent or outcome it states, even before an index names that
// operation, and its generation tells two publications of the same state
// apart. Neither member grants lifecycle work.
type MutationRecord struct {
	Version     int               `json:"version"`
	Generation  uint64            `json:"generation"`
	OperationID string            `json:"operationId,omitempty"`
	Operation   MutationOperation `json:"operation"`
	Ownership   MutationOwnership `json:"ownership"`
}

func InitialMutationRecord() MutationRecord {
	return MutationRecord{Version: MutationRecordVersion, Generation: 1, Operation: MutationNone, Ownership: OwnershipNone}
}

func (m MutationRecord) Evidence() Evidence {
	return Evidence{Operation: m.Operation, Ownership: m.Ownership}
}

func (m MutationRecord) valid() bool {
	if m.Version != MutationRecordVersion || m.Generation == 0 || !m.Evidence().Valid() {
		return false
	}
	if m.OperationID == "" {
		return m.Evidence() == PristineEvidence()
	}
	return ValidOperationID(m.OperationID)
}

// Advance is the record one publication after m, naming operation in
// evidence. Restoring an earlier state advances the generation too.
func (m MutationRecord) Advance(operation string, evidence Evidence) (MutationRecord, error) {
	if !m.valid() || m.Generation == math.MaxUint64 {
		return MutationRecord{}, stateError("context mutation generation cannot advance")
	}
	next := MutationRecord{Version: MutationRecordVersion, Generation: m.Generation + 1, OperationID: operation,
		Operation: evidence.Operation, Ownership: evidence.Ownership}
	if !next.valid() {
		return MutationRecord{}, stateError("context mutation record has no valid operation and state")
	}
	return next, nil
}

// ImmediatelyPrecedes reports whether next is exactly one publication after m.
func (m MutationRecord) ImmediatelyPrecedes(next MutationRecord) bool {
	return m.valid() && next.valid() && m.Generation < math.MaxUint64 && next.Generation == m.Generation+1
}

func (m MutationRecord) Bytes() ([]byte, error) {
	if !m.valid() {
		return nil, stateError("context mutation record has no valid generation, operation and state")
	}
	return canonicaljson.Encode(m, canonicaljson.Line)
}

// ReadMutationRecord accepts only the complete canonical record, so neither
// an operation nor a generation is ever inferred.
func ReadMutationRecord(data []byte) (MutationRecord, bool) {
	if len(data) == 0 || len(data) > maxEvidenceBytes {
		return MutationRecord{}, false
	}
	var m MutationRecord
	if err := canonicaljson.DecodeClosed(data, &m); err != nil {
		return MutationRecord{}, false
	}
	written, err := m.Bytes()
	if err != nil || !bytes.Equal(data, written) {
		return MutationRecord{}, false
	}
	return m, true
}

// ReadEvidence is the one reading the context guard grants a disposition
// from: the state pair of a canonical mutation record. Anything else is
// missing, corrupt or unsupported evidence, which reads as nothing.
func ReadEvidence(data []byte) (Evidence, bool) {
	record, ok := ReadMutationRecord(data)
	return record.Evidence(), ok
}

func EvidenceOwed(verb Verb, staged bool, data []byte) (bool, error) {
	implied, err := EvidenceFor(verb, OperationDone, staged)
	if err != nil {
		return false, err
	}
	read, ok := ReadEvidence(data)
	return !ok || read != implied, nil
}

// EvidenceFor maps an operation to the evidence its context must carry before
// the next effect. A whole destroy that completed releases ownership, a staged
// one keeps what it left, and every other state retains it.
func EvidenceFor(verb Verb, state OperationState, staged bool) (Evidence, error) {
	if verb != Apply && verb != Destroy {
		return Evidence{}, stateError("lifecycle verb is not recognized")
	}
	if !ValidOperationState(state) {
		return Evidence{}, stateError("lifecycle operation state is not recognized")
	}
	if staged && verb != Destroy {
		return Evidence{}, stateError("only a destroy is staged")
	}
	if verb == Destroy && state == OperationDone && staged {
		return Evidence{Operation: MutationNone, Ownership: OwnershipRetained}, nil
	}
	if verb == Destroy && state == OperationDone {
		return PristineEvidence(), nil
	}
	switch state {
	case OperationDone:
		return Evidence{Operation: MutationApplied, Ownership: OwnershipRetained}, nil
	case OperationFailed:
		return Evidence{Operation: MutationFailed, Ownership: OwnershipRetained}, nil
	case OperationUnknown:
		return Evidence{Operation: MutationUnknown, Ownership: OwnershipRetained}, nil
	}
	return Evidence{Operation: MutationPending, Ownership: OwnershipRetained}, nil
}
