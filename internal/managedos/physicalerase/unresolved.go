package physicalerase

import (
	"encoding/json"
	api "github.com/crmarques/bootwright/api/v1alpha1"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type unreadable struct {
	kind    lifecycle.UnknownKind
	detail  string
	decode  error
	refused error
}

func unreadableEvidence(kind lifecycle.UnknownKind, detail string) *unreadable {
	return &unreadable{kind: kind, detail: detail}
}

func driftedEvidence(detail string) *unreadable {
	return &unreadable{kind: lifecycle.UnknownDriftedFrozen, detail: detail, refused: stopReceiptIncomplete.Fail(detail, "")}
}

func (u *unreadable) cause(subject, host string) *lifecycle.UnknownCause {
	if u.decode != nil {
		cause := lifecycle.Undecodable(subject, u.decode)
		cause.Host = host
		return cause
	}
	return &lifecycle.UnknownCause{Kind: u.kind, Subject: subject, Host: host, Detail: u.detail}
}

func readEraseEvidence(digest string, data []byte) (EraseEvidence, *unreadable) {
	if len(data) == 0 {
		return EraseEvidence{}, unreadableEvidence(lifecycle.UnknownUnanswered, "the erase returned no evidence")
	}
	proof, err := reconciliation.DecodeEvidence[EraseEvidence](data, 32768, "physical erase")
	switch {
	case err != nil:
		return proof, &unreadable{kind: lifecycle.UnknownUndecodable, decode: err}
	case proof.Version != EraseImplementation:
		return proof, unreadableEvidence(lifecycle.UnknownForeign, "its evidence names the contract "+proof.Version+", not "+EraseImplementation)
	case proof.Request != digest:
		return proof, unreadableEvidence(lifecycle.UnknownForeign, "its evidence names another erase request")
	}
	return proof, nil
}

func removalReading(effective EraseRequest, waived bool, digest string, data []byte) (reconciliation.EffectState, *unreadable) {
	proof, unread := readEraseEvidence(digest, data)
	if unread != nil {
		return reconciliation.EffectUnknown, unread
	}
	if waived {
		switch {
		case proof.Prepared && proof.Removed && proof.Retained && proof.Receipt == nil:
			return reconciliation.EffectCompleted, nil
		case !proof.Removed && !proof.Retained:
			return reconciliation.EffectPartial, nil
		case !proof.Retained:
			return reconciliation.EffectUnknown, driftedEvidence("it records an erase, though the waiver erased nothing")
		case !proof.Prepared:
			return reconciliation.EffectUnknown, driftedEvidence("it records the waiver without a prepared policy")
		case proof.Receipt != nil:
			return reconciliation.EffectUnknown, driftedEvidence("it records an erase receipt, though the waiver erased nothing")
		}
		return reconciliation.EffectUnknown, driftedEvidence("it records the waiver's withdrawal of custody unfinished")
	}
	if proof.Prepared && proof.Removed && !proof.Retained {
		err := validateEraseReceipt(proof.Receipt, effective, digest)
		switch {
		case err == nil:
			return reconciliation.EffectCompleted, nil
		case diagnostics.Of(err)[0].Code == stopEvidenceMismatch.Code:
			return reconciliation.EffectUnknown, unreadableEvidence(lifecycle.UnknownForeign, "its receipt names another MAC set than the Machine's")
		}
		return reconciliation.EffectUnknown, &unreadable{kind: lifecycle.UnknownDriftedFrozen, detail: diagnostics.Of(err)[0].Message, refused: err}
	}
	switch {
	case !proof.Removed && !proof.Retained:
		return reconciliation.EffectPartial, nil
	case proof.Retained:
		return reconciliation.EffectUnknown, driftedEvidence("it records a waiver this removal did not authorize")
	}
	return reconciliation.EffectUnknown, driftedEvidence("it records the removal without a prepared policy")
}

func applyReading(digest string, data []byte) *unreadable {
	proof, unread := readEraseEvidence(digest, data)
	if unread == nil && !proof.Prepared {
		return driftedEvidence("it records the verified policy as not prepared")
	}
	return unread
}

func (Capability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	request, err := DecodeEraseRequest(block.Request)
	if err != nil {
		return lifecycle.Unresolved{}, false
	}
	host := "Machine " + request.Install.Identity.Object
	var unread *unreadable
	subject := "the physical erase policy"
	if verb == reconciliation.Destroy {
		effective := request
		if block.Relaxation != lifecycle.EraseRetain {
			if effective, err = relaxedRequest(request, block.Relaxation); err != nil {
				return lifecycle.Unresolved{}, false
			}
		}
		subject = "the physical erase of the declared disks"
		_, unread = removalReading(effective, block.Relaxation == lifecycle.EraseRetain, block.RequestDigest, data)
	} else {
		unread = applyReading(block.RequestDigest, data)
	}
	if unread == nil {
		return lifecycle.Unresolved{}, false
	}
	if unread.refused != nil {
		if drifted, ok := lifecycle.Drifted(verb, subject, host, unread.refused); ok {
			return drifted, true
		}
	}
	return unread.cause(subject, host).Unresolved(), true
}

func (Capability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.Machine)
}
