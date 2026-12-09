package vsphere

import (
	"encoding/json"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func (MachineCapability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, evidence json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return lifecycle.Unresolved{}, false
	}
	subject, host := "the vSphere VM "+r.Folder+"/"+r.Name, "vCenter "+r.Server
	cause := lifecycle.UnknownCause{Subject: subject, Host: host}
	if len(evidence) == 0 {
		cause.Kind, cause.Detail = lifecycle.UnknownUnanswered, "its observation returned no evidence"
		return cause.Unresolved(), true
	}
	observed, err := reconciliation.DecodeEvidence[Evidence](evidence, 64<<10, "machine")
	switch {
	case err != nil:
		undecodable := lifecycle.Undecodable(subject, err)
		undecodable.Host = host
		return undecodable.Unresolved(), true
	case observed.Request != block.RequestDigest:
		cause.Kind, cause.Detail = lifecycle.UnknownForeign, "its evidence names another VM request"
	case observed.Foreign:
		cause.Kind, cause.Detail = lifecycle.UnknownForeign, "a VM of that name exists and does not carry this context's ownership"
	case !observed.Answered:
		cause.Kind, cause.Detail = lifecycle.UnknownUnanswered, "vCenter did not answer for it"
	case observed.InFlight:
		cause.Kind, cause.Detail = lifecycle.UnknownInFlight, "a vCenter creation of it begun since its apply's intent has not ended"
	case !instanceUUID.MatchString(observed.VCenterUUID):
		cause.Kind, cause.Detail = lifecycle.UnknownContradictory, "the server did not identify itself with a vCenter instance UUID"
	default:
		effect, refused := lifecycle.ReadEffect(MachineCapability{}.mutation().Reading(r, block.RequestDigest), verb, evidence)
		if effect != reconciliation.EffectUnknown {
			return lifecycle.Unresolved{}, false
		}
		return lifecycle.Drifted(verb, subject, host, refused)
	}
	return cause.Unresolved(), true
}

func (MachineCapability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.Machine, lifecycle.AuthoredFieldCoverage(api.InfraProvider)...)
}
