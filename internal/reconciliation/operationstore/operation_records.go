package operationstore

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	operationStatusVersion  = 1
	MaxOperationStatusBytes = 512 << 10
	boundaryPause           = "boundary"
)

// operationRegistration is the only shape written to operation.json. A
// status replacement cannot write this type or revise any frozen link.
type operationRegistration struct {
	Version              int                 `json:"version"`
	ID                   string              `json:"id"`
	Verb                 reconciliation.Verb `json:"verb"`
	Context              string              `json:"context"`
	OwnershipID          string              `json:"ownershipId"`
	Revision             string              `json:"revision"`
	InputDigest          string              `json:"inputDigest"`
	PlanDigest           string              `json:"planDigest"`
	AutomationDigest     string              `json:"automationDigest"`
	Contracts            map[string]string   `json:"contracts"`
	Executable           Executable          `json:"executable"`
	Closure              *Closure            `json:"closure,omitempty"`
	PreviousPublished    string              `json:"previousPublished"`
	ApplyInvocation      int                 `json:"applyInvocation,omitempty"`
	Source               string              `json:"source"`
	Replaces             string              `json:"replaces,omitempty"`
	Stage                *Stage              `json:"stage,omitempty"`
	DeferredSourceProofs []string            `json:"deferredSourceProofs,omitempty"`
	Predecessor          string              `json:"predecessor,omitempty"`
	Restores             string              `json:"restores,omitempty"`
	Created              string              `json:"created"`
}

// operationStatus is tied to the complete exclusive registration, including
// the context owner and exact operation. Its bindings are never applied to
// another registration, even if a file with the same name is substituted.
type operationStatus struct {
	Version            int                           `json:"version"`
	RegistrationDigest string                        `json:"registrationDigest"`
	Bindings           []string                      `json:"bindings"`
	Rebound            map[string]string             `json:"rebound,omitempty"`
	State              reconciliation.OperationState `json:"state"`
	PauseCause         string                        `json:"pauseCause,omitempty"`
	LogFault           bool                          `json:"logFault"`
	Updated            string                        `json:"updated"`
}

func registrationOf(op Operation) operationRegistration {
	return operationRegistration{
		Version: op.Version, ID: op.ID, Verb: op.Verb, Context: op.Context, OwnershipID: op.OwnershipID,
		Revision: op.Revision, InputDigest: op.InputDigest, PlanDigest: op.PlanDigest, AutomationDigest: op.AutomationDigest,
		Contracts: op.Contracts, Executable: op.Executable, Closure: op.Closure,
		PreviousPublished: op.PreviousPublished, ApplyInvocation: op.ApplyInvocation, Source: op.Source, Replaces: op.Replaces,
		Stage: op.Stage, DeferredSourceProofs: op.DeferredSourceProofs, Predecessor: op.Predecessor, Restores: op.Restores, Created: op.Created,
	}
}

func statusOf(op Operation, registration []byte) operationStatus {
	return operationStatus{Version: operationStatusVersion, RegistrationDigest: registrationDigest(registration),
		Bindings: op.Bindings, Rebound: op.Rebound, State: op.State, PauseCause: pauseCause(op.State), LogFault: op.LogFault, Updated: op.Updated}
}

func pauseCause(state reconciliation.OperationState) string {
	if state == reconciliation.OperationPaused {
		return boundaryPause
	}
	return ""
}

func registrationDigest(registration []byte) string {
	digest := sha256.Sum256(registration)
	return hex.EncodeToString(digest[:])
}

func (r operationRegistration) join(status operationStatus) Operation {
	return Operation{
		Version: r.Version, ID: r.ID, Verb: r.Verb, Context: r.Context, OwnershipID: r.OwnershipID, Revision: r.Revision, InputDigest: r.InputDigest,
		PlanDigest: r.PlanDigest, AutomationDigest: r.AutomationDigest, Contracts: r.Contracts, Executable: r.Executable, Closure: r.Closure,
		PreviousPublished: r.PreviousPublished, ApplyInvocation: r.ApplyInvocation, Source: r.Source, Replaces: r.Replaces, Stage: r.Stage,
		DeferredSourceProofs: r.DeferredSourceProofs, Predecessor: r.Predecessor, Restores: r.Restores, Created: r.Created,
		Bindings: status.Bindings, Rebound: status.Rebound, State: status.State, LogFault: status.LogFault, Updated: status.Updated,
	}
}

type operationBytes struct {
	registration []byte
	status       []byte
}

func (r operationBytes) statusLimit() int {
	return min(MaxOperationStatusBytes, MaxOperationBytes-len(r.registration))
}

// EncodeOperationRecords returns the two canonical record encodings without
// publishing any files. Status is qualified to the exact registration bytes.
func EncodeOperationRecords(op Operation) (registration, status []byte, err error) {
	records, err := encodeOperation(op)
	return records.registration, records.status, err
}

func encodeOperation(op Operation) (operationBytes, error) {
	registration, err := encode(registrationOf(op), MaxOperationBytes)
	if err != nil {
		return operationBytes{}, err
	}
	status, err := encodeOperationStatus(op, registration)
	if err != nil {
		return operationBytes{}, err
	}
	return operationBytes{registration: registration, status: status}, nil
}

func encodeOperationStatus(op Operation, registration []byte) ([]byte, error) {
	status, err := encode(statusOf(op, registration), MaxOperationStatusBytes)
	if err != nil {
		return nil, err
	}
	if len(registration)+len(status) > MaxOperationBytes {
		return nil, boundError("lifecycle registration and status exceed their combined bound")
	}
	return status, nil
}
