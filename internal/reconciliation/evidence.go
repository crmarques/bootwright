package reconciliation

import (
	"bytes"
	"encoding/json"
	"fmt"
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

// Evidence is the closed version-1 mutation record: the guard's disposition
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

func (e Evidence) Bytes() ([]byte, error) {
	if !e.Valid() {
		return nil, stateError("context mutation evidence is not a recognized state")
	}
	return fmt.Appendf(nil, "{\"version\":1,\"operation\":%q,\"ownership\":%q}\n", e.Operation, e.Ownership), nil
}

// ReadEvidence is the one reading of a mutation record the context guard
// grants a disposition from: a single version-1 object holding the version,
// operation and ownership members once each, in any order and spacing, with a
// recognized state. Anything else is missing, corrupt or unsupported evidence,
// which reads as nothing.
func ReadEvidence(data []byte) (Evidence, bool) {
	if len(data) == 0 || len(data) > maxEvidenceBytes {
		return Evidence{}, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return Evidence{}, false
	}
	seen := map[string]bool{}
	var evidence Evidence
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			return Evidence{}, false
		}
		seen[key] = true
		if token, err = decoder.Token(); err != nil {
			return Evidence{}, false
		}
		switch key {
		case "version":
			number, ok := token.(json.Number)
			if !ok || string(number) != "1" {
				return Evidence{}, false
			}
		case "operation":
			operation, ok := token.(string)
			if !ok {
				return Evidence{}, false
			}
			evidence.Operation = MutationOperation(operation)
		case "ownership":
			ownership, ok := token.(string)
			if !ok {
				return Evidence{}, false
			}
			evidence.Ownership = MutationOwnership(ownership)
		default:
			return Evidence{}, false
		}
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') || len(seen) != 3 {
		return Evidence{}, false
	}
	if len(bytes.TrimLeft(data[decoder.InputOffset():], " \t\r\n")) != 0 {
		return Evidence{}, false
	}
	return evidence, evidence.Valid()
}

func EvidenceOwed(verb Verb, staged bool, data []byte) (bool, error) {
	implied, err := EvidenceFor(verb, OperationDone, staged)
	if err != nil {
		return false, err
	}
	bytes, err := implied.Bytes()
	if err != nil {
		return false, err
	}
	return string(data) != string(bytes), nil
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
