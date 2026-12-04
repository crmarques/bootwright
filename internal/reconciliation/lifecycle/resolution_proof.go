package lifecycle

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type Proof string

const (
	ProofNone         Proof = ""
	ProofApplyCheck   Proof = "apply-check"
	ProofRemovalCheck Proof = "removal-check"
	ProofDeclared     Proof = "declared"
)

func ResolutionProof(attempt operationstore.HistoryAttempt) Proof {
	switch {
	case attempt.Resolution == 0:
		return ProofNone
	case !attempt.DuringRemoval, attempt.Effect == reconciliation.EffectCompleted:
		return ProofApplyCheck
	case attempt.Outcome == reconciliation.OutcomeFailed && attempt.Effect == reconciliation.EffectUnknown:
		return ProofDeclared
	}
	return ProofRemovalCheck
}
