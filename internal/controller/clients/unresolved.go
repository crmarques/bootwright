package clients

import (
	"encoding/json"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func (Capability) Unresolved(reconciliation.Verb, reconciliation.Block, json.RawMessage, []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	return lifecycle.Unresolved{}, false
}

func (Capability) RecordsNoUnknownEvidence() string {
	return "its resolution reads presence again and proves the selected closure complete or absent, and a reading it cannot make is its failure (specs/controller.md#the-controller-stage)"
}
