package hostfirewall

import (
	"encoding/json"
	api "github.com/crmarques/bootwright/api/v1alpha1"

	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const firewallSubject = "the host firewall"

func evidenceCause(request FirewallRequest, digest string, data []byte, removal bool) *lifecycle.UnknownCause {
	cause := &lifecycle.UnknownCause{Subject: firewallSubject, Host: "Machine " + request.Identity.Object}
	if len(data) == 0 {
		cause.Kind, cause.Detail = lifecycle.UnknownUnanswered, "the firewall adapter returned no evidence"
		return cause
	}
	evidence, err := reconciliation.DecodeEvidence[FirewallEvidence](data, installation.MaxEvidenceBytes, "host firewall")
	switch {
	case err != nil:
		cause = lifecycle.Undecodable(firewallSubject, err)
		cause.Host = "Machine " + request.Identity.Object
		return cause
	case evidence.Request != digest:
		cause.Kind, cause.Detail = lifecycle.UnknownForeign, "its evidence names another firewall request"
		return cause
	case evidence.Version != FirewallEvidenceVersion:
		cause.Kind, cause.Detail = lifecycle.UnknownForeign, "its evidence names the version "+evidence.Version+", not "+FirewallEvidenceVersion
		return cause
	case evidence.Retired:
		cause.Kind, cause.Detail = lifecycle.UnknownContradictory, "its evidence is a retirement receipt, not an observation of the firewall"
		return cause
	}
	_, unread := readFirewall(evidence, request, nil, removal)
	if unread == nil {
		return nil
	}
	cause.Kind, cause.Detail = unread.kind, unread.detail
	return cause
}

func (Capability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		return lifecycle.Unresolved{}, false
	}
	cause := evidenceCause(request, block.RequestDigest, data, verb == reconciliation.Destroy)
	if cause == nil {
		return lifecycle.Unresolved{}, false
	}
	return cause.Unresolved(), true
}

func (Capability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.Machine)
}
