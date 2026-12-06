package account

import (
	"encoding/json"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func (Capability) Unresolved(reconciliation.Verb, reconciliation.Block, json.RawMessage, []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	return lifecycle.Unresolved{}, false
}

func (Capability) FieldCoverage() []lifecycle.FieldCoverage { return nil }
