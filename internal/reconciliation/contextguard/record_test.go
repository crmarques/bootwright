package contextguard

import (
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const testOperationID = "op-00112233445566778899aabbccddeeff"

// mutationRecord is the canonical record stating evidence: the pristine record
// context init writes, or the record one publication after it naming an
// operation.
func mutationRecord(evidence reconciliation.Evidence) ([]byte, error) {
	record := reconciliation.InitialMutationRecord()
	if evidence != reconciliation.PristineEvidence() {
		var err error
		if record, err = record.Advance(testOperationID, evidence); err != nil {
			return nil, err
		}
	}
	return record.Bytes()
}

func recordBytes(t testing.TB, evidence reconciliation.Evidence) []byte {
	t.Helper()
	data, err := mutationRecord(evidence)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
