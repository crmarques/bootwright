package instance

import (
	"encoding/json"
	"strings"

	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"

	"github.com/crmarques/bootwright/internal/addons/clusterobjects/driver"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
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

func (Capability) OwnedClusterObjects(block reconciliation.Block, data json.RawMessage) []lifecycle.AddonClusterObject {
	evidence, err := decodeEvidence(data, block.RequestDigest)
	if err != nil || evidence.Retired || !evidence.Postcondition {
		return nil
	}
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return nil
	}
	program, err := request.Objects()
	if err != nil || co.EvaluateEvidence(program, evidence.Evidence) != co.Completed {
		return nil
	}
	objects := make([]lifecycle.AddonClusterObject, 0, len(evidence.Receipts))
	for _, receipt := range evidence.Receipts {
		group, _, hasGroup := strings.Cut(receipt.APIVersion, "/")
		if !hasGroup {
			group = ""
		}
		objects = append(objects, lifecycle.AddonClusterObject{
			Group: group, Kind: receipt.Kind, Namespace: receipt.Namespace, Name: receipt.Name, UID: receipt.UID,
		})
	}
	return objects
}
