package instance

import (
	"encoding/json"

	"github.com/crmarques/bootwright/internal/addons/clusterobjects/driver"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type Evidence = driver.Evidence

func decodeEvidence(data []byte, digest string) (Evidence, error) {
	return driver.DecodeEvidence(data, digest, EvidenceVersion)
}
func effectOf(data []byte, request Request, digest string) (reconciliation.EffectState, error) {
	program, err := request.Objects()
	if err != nil {
		return reconciliation.EffectUnknown, err
	}
	return driver.Effect(data, program, digest, EvidenceVersion)
}
func retirement(digest string) (json.RawMessage, error) {
	return driver.Retirement(digest, EvidenceVersion)
}
func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	evidence, err := decodeEvidence(data, block.RequestDigest)
	if err != nil {
		return err
	}
	if evidence.Retired != (verb == reconciliation.Destroy) {
		return addonCompletionUnproved.Fail("add-on evidence records the effect of another verb", "")
	}
	return nil
}
