package lifecycle

import (
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func TestResolutionProofIsDerivedFromTheRecord(t *testing.T) {
	for _, tc := range []struct {
		name    string
		attempt operationstore.HistoryAttempt
		want    Proof
	}{
		{"an attempt", operationstore.HistoryAttempt{Number: 1, Outcome: reconciliation.OutcomeFailed, Effect: reconciliation.EffectUnknown}, ProofNone},
		{"an apply's own resolution", operationstore.HistoryAttempt{Number: 1, Resolution: 1, Outcome: reconciliation.OutcomeFailed, Effect: reconciliation.EffectNoEffect}, ProofApplyCheck},
		{"a removal's resolution the apply check proved done", operationstore.HistoryAttempt{Number: 1, Resolution: 1, DuringRemoval: true, Outcome: reconciliation.OutcomeUnchanged, Effect: reconciliation.EffectCompleted}, ProofApplyCheck},
		{"a removal's resolution settled unread", operationstore.HistoryAttempt{Number: 1, Resolution: 1, DuringRemoval: true, Outcome: reconciliation.OutcomeFailed, Effect: reconciliation.EffectUnknown}, ProofDeclared},
		{"a removal's resolution its check read", operationstore.HistoryAttempt{Number: 1, Resolution: 1, DuringRemoval: true, Outcome: reconciliation.OutcomeFailed, Effect: reconciliation.EffectNoEffect}, ProofRemovalCheck},
		{"a removal's resolution its check left unknown", operationstore.HistoryAttempt{Number: 1, Resolution: 2, DuringRemoval: true, Outcome: reconciliation.OutcomeUnknown, Effect: reconciliation.EffectUnknown}, ProofRemovalCheck},
		{"an apply's own resolution failed and unknown", operationstore.HistoryAttempt{Number: 1, Resolution: 1, Outcome: reconciliation.OutcomeFailed, Effect: reconciliation.EffectUnknown}, ProofApplyCheck},
	} {
		if got := ResolutionProof(tc.attempt); got != tc.want {
			t.Errorf("%s: proof = %q, want %q", tc.name, got, tc.want)
		}
	}
}
