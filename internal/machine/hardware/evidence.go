package hardware

import (
	"encoding/json"
	"regexp"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const maxEvidenceBytes = 32 << 10

var permanentAddress = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

type Evidence struct {
	Absent        bool     `json:"absent"`
	Addresses     []string `json:"addresses"`
	Postcondition bool     `json:"postcondition"`
	Request       string   `json:"request"`
	Version       string   `json:"version"`
}

func decodeEvidence(data []byte) (Evidence, error) {
	evidence, err := reconciliation.DecodeEvidence[Evidence](data, maxEvidenceBytes, "machine hardware")
	if err != nil {
		return Evidence{}, err
	}
	malformed := hardwareEvidenceMalformed.Fail("the machine hardware evidence is malformed", "")
	if evidence.Version != EvidenceVersion || len(evidence.Addresses) > MaxAddresses || !slices.IsSorted(evidence.Addresses) ||
		len(slices.Compact(slices.Clone(evidence.Addresses))) != len(evidence.Addresses) || evidence.Absent && len(evidence.Addresses) != 0 {
		return Evidence{}, malformed
	}
	for _, address := range evidence.Addresses {
		if !permanentAddress.MatchString(address) {
			return Evidence{}, malformed
		}
	}
	return evidence, nil
}

func presence(data []byte, digest string) (Evidence, error) {
	evidence, err := decodeEvidence(data)
	if err != nil {
		return Evidence{}, err
	}
	if evidence.Request != digest || evidence.Absent || !evidence.Postcondition {
		return Evidence{}, hardwareEvidenceIncomplete.Fail("the machine hardware evidence proves no complete read of its host's permanent hardware addresses", "")
	}
	return evidence, nil
}

func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	if verb == reconciliation.Destroy {
		if len(data) != 0 {
			return hardwareEvidenceMalformed.Fail("the machine hardware release records evidence, but it is settled by declaration", "")
		}
		return nil
	}
	_, err := presence(data, block.RequestDigest)
	return err
}
