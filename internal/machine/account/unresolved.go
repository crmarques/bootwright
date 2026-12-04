package account

import (
	"encoding/json"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func (Capability) Unresolved(reconciliation.Verb, reconciliation.Block, json.RawMessage, []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	return lifecycle.Unresolved{}, false
}

func (Capability) RecordsNoUnknownEvidence() string {
	return "its observation reads the account ready, partial or absent, and a reading it cannot make is its failure (specs/api/machines.md#managed-lifecycle-enrollment)"
}
