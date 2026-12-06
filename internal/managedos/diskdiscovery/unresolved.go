package diskdiscovery

import (
	"encoding/json"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"slices"

	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func inventorySubject(r DiscoveryRequest) string {
	if r.Agent != nil {
		return "the Linux root proof"
	}
	return "the disk inventory"
}

func evidenceCause(r DiscoveryRequest, digest string, data []byte) *lifecycle.UnknownCause {
	cause := &lifecycle.UnknownCause{Subject: inventorySubject(r), Host: "Machine " + r.Identity.Object}
	if len(data) == 0 {
		cause.Kind, cause.Detail = lifecycle.UnknownUnanswered, "the discovery boot returned no evidence"
		return cause
	}
	proof, err := reconciliation.DecodeEvidence[DiscoveryEvidence](data, diskselection.MaxReportBytes+4096, "disk discovery")
	var report diskselection.Report
	if err == nil && proof.Version == DiscoveryVersion && proof.Request == digest && len(proof.Report) != 0 {
		report, err = diskselection.DecodeReport(proof.Report)
	}
	switch {
	case err != nil:
		cause = lifecycle.Undecodable(cause.Subject, err)
		cause.Host = "Machine " + r.Identity.Object
	case proof.Version != DiscoveryVersion:
		cause.Kind, cause.Detail = lifecycle.UnknownForeign, "its evidence names the contract "+proof.Version+", not "+DiscoveryVersion
	case proof.Request != digest:
		cause.Kind, cause.Detail = lifecycle.UnknownForeign, "its evidence names another discovery request"
	case !proof.Completed:
		return nil
	case !proof.Cleaned:
		cause.Kind, cause.Detail = lifecycle.UnknownContradictory, "it reports the inventory completed without the cleanup of its temporary boot"
	case report.Validate() != nil:
		cause.Kind, cause.Detail = lifecycle.UnknownContradictory, "it reports the inventory completed with no valid report"
	case bindingElsewhere(r, digest, report.Binding):
		cause.Kind, cause.Detail = lifecycle.UnknownForeign, "its report was taken for another Machine, request, media or tool"
	case r.Agent != nil && (proof.BootStartedAt <= 0 || report.Source != diskselection.SourceLinux):
		cause.Kind, cause.Detail = lifecycle.UnknownContradictory, "it reports a Linux root proof without a Linux boot of this Machine"
	default:
		return nil
	}
	return cause
}

func bindingElsewhere(r DiscoveryRequest, digest string, b diskselection.Binding) bool {
	return b.Machine != r.Identity.Object || b.RequestDigest != digest || b.MediaSHA256 != r.BootMedia.SHA256 || b.ToolDigest != DiscoveryContentDigest() || !slices.Equal(b.MACs, discoveryMACs(r))
}

func (Capability) Unresolved(_ reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	r, err := DecodeDiscoveryRequest(block.Request)
	if err != nil {
		return lifecycle.Unresolved{}, false
	}
	cause := evidenceCause(r, block.RequestDigest, data)
	if cause == nil {
		return lifecycle.Unresolved{}, false
	}
	return cause.Unresolved(), true
}

func (Capability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.Machine)
}
