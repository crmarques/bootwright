package contextfs

import (
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const testOperationID = "op-00112233445566778899aabbccddeeff"

// mutationJSON is the canonical mutation record stating operation and
// ownership: the pristine record context init writes for none and none,
// otherwise the record exactly one generation after it. An operation no record
// states stays spelled out, so it reads as unsupported.
func mutationJSON(operation, ownership string) string {
	if operation == "none" && ownership == "none" {
		return pristineMutation
	}
	return `{"version":1,"generation":2,"operationId":"` + testOperationID + `","operation":"` + operation + `","ownership":"` + ownership + `"}` + "\n"
}

// mutationBytes is the record exactly one generation after a freshly
// initialized context's, naming testOperationID.
func mutationBytes(t testing.TB, evidence reconciliation.Evidence) []byte {
	t.Helper()
	return advancedBytes(t, reconciliation.InitialMutationRecord(), evidence)
}

// nextMutationBytes is the record exactly one generation after the one held
// bytes state, whatever generation an interrupted publication left.
func nextMutationBytes(t testing.TB, held []byte, evidence reconciliation.Evidence) []byte {
	t.Helper()
	record, ok := reconciliation.ReadMutationRecord(held)
	if !ok {
		t.Fatalf("the held mutation record %q is not canonical", held)
	}
	return advancedBytes(t, record, evidence)
}

func advancedBytes(t testing.TB, held reconciliation.MutationRecord, evidence reconciliation.Evidence) []byte {
	t.Helper()
	record, err := held.Advance(testOperationID, evidence)
	if err != nil {
		t.Fatal(err)
	}
	data, err := record.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return data
}
