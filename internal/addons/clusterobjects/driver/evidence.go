package driver

import (
	"encoding/json"
	"slices"

	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type Evidence struct {
	co.Evidence
	Postcondition bool     `json:"postcondition"`
	Removed       []co.Ref `json:"removed,omitempty"`
	Request       string   `json:"request"`
	Retired       bool     `json:"retired,omitempty"`
	Version       string   `json:"version"`
}

func DecodeEvidence(data []byte, digest, version string) (Evidence, error) {
	e, err := reconciliation.DecodeEvidence[Evidence](data, 64<<10, "add-on instance")
	if err != nil {
		return Evidence{}, err
	}
	if e.Version != version || e.Request != digest {
		return Evidence{}, clusterobjectsEvidenceMismatch.Fail("add-on evidence names another request or version", "")
	}
	if err := co.ValidateEvidence(co.Evidence{Observations: removedRefs(e.Removed)}); err != nil || len(e.Removed) != 0 && !e.Retired {
		return Evidence{}, clusterobjectsEvidenceUnsafe.Fail("cluster object evidence contains unsafe native values", "")
	}
	if err := co.ValidateEvidence(e.Evidence); err != nil {
		return Evidence{}, clusterobjectsEvidenceUnsafe.Fail("cluster object evidence contains unsafe native values", "")
	}
	return e, nil
}
func Effect(data []byte, program co.Program, digest, version string) (reconciliation.EffectState, error) {
	e, err := DecodeEvidence(data, digest, version)
	if err != nil {
		return reconciliation.EffectUnknown, err
	}
	if e.Retired {
		return reconciliation.EffectUnknown, nil
	}
	switch co.EvaluateEvidence(program, e.Evidence) {
	case co.Completed:
		if e.Postcondition {
			return reconciliation.EffectCompleted, nil
		}
		return reconciliation.EffectPartial, nil
	case co.NoEffect:
		return reconciliation.EffectNoEffect, nil
	case co.Partial:
		return reconciliation.EffectPartial, nil
	default:
		return reconciliation.EffectUnknown, nil
	}
}
func Retirement(digest, version string) (json.RawMessage, error) {
	return co.Canonical(Evidence{Version: version, Request: digest, Postcondition: true, Retired: true})
}

func removedRefs(refs []co.Ref) []co.ObjectObservation {
	observations := make([]co.ObjectObservation, 0, len(refs))
	for _, ref := range refs {
		observations = append(observations, co.ObjectObservation{Ref: ref})
	}
	return observations
}

func Removed(data []byte, receipts []co.Receipt, digest, version string) (reconciliation.EffectState, error) {
	e, err := DecodeEvidence(data, digest, version)
	switch {
	case err != nil:
		return reconciliation.EffectUnknown, err
	case !e.Retired || e.Unknown:
		return reconciliation.EffectUnknown, nil
	}
	gone := 0
	for _, receipt := range receipts {
		if slices.Contains(e.Removed, receipt.Ref) {
			gone++
		}
	}
	switch {
	case gone == len(receipts) && e.Postcondition:
		return reconciliation.EffectCompleted, nil
	case gone == 0:
		return reconciliation.EffectNoEffect, nil
	}
	return reconciliation.EffectPartial, nil
}

func SafeEvidence(data []byte, digest, version string) json.RawMessage {
	if _, err := DecodeEvidence(data, digest, version); err != nil {
		return nil
	}
	return append(json.RawMessage(nil), data...)
}
