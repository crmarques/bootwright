package baremetal

import (
	"encoding/json"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Unresolved says why an apply's observation of this machine proved nothing,
// from the evidence it recorded: evidence this request's own that the presence
// proof refuses is named by that refusal. A removal always completes, so it
// never leaves the block unknown from evidence. Empty evidence, evidence for
// another request and evidence that does not decode are left to the engine's
// general reason.
func (MachineCapability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, evidence json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	request, err := DecodeRequest(block.Request)
	if err != nil || len(evidence) == 0 || verb == reconciliation.Destroy {
		return lifecycle.Unresolved{}, false
	}
	if _, err := decodeEvidence(evidence, block.RequestDigest); err != nil {
		return lifecycle.Unresolved{}, false
	}
	refused := ValidatePresence(evidence, request, block.RequestDigest)
	if refused == nil {
		return lifecycle.Unresolved{}, false
	}
	return lifecycle.Drifted(verb, "Machine "+block.Object, lifecycle.PlacedOn(request.Placement), refused)
}

func (MachineCapability) FieldCoverage() []lifecycle.FieldCoverage {
	machine := lifecycle.AuthoredFieldCoverage(api.Machine,
		lifecycle.FieldCoverage{
			Kind: api.Machine, Path: "spec.hardware.nics[].macAddress", Class: lifecycle.CoverageProved,
			Check: baremetalInventoryMismatch.Code, WholeSet: true, Reason: "the complete MAC address set matches the frozen set",
		},
		lifecycle.FieldCoverage{Kind: api.Machine, Path: "spec.hardware.bmc.credentialsRef", Class: lifecycle.CoverageUnobserved, Reason: "the credential reference names a Secret"},
		lifecycle.FieldCoverage{Kind: api.Machine, Path: "spec.hardware.bmc.address", Class: lifecycle.CoverageUnobserved, Reason: "the read goes through the configured controller address"},
	)
	return lifecycle.AuthoredFieldCoverage(api.InfraProvider, machine...)
}
