package contexts_test

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const testOperationID = "op-00112233445566778899aabbccddeeff"

// The canonical records of a retained apply in each state it can rest in.
const (
	pendingEvidence = `{"version":1,"generation":2,"operationId":"` + testOperationID + `","operation":"pending","ownership":"retained"}` + "\n"
	failedEvidence  = `{"version":1,"generation":2,"operationId":"` + testOperationID + `","operation":"failed","ownership":"retained"}` + "\n"
	unknownEvidence = `{"version":1,"generation":2,"operationId":"` + testOperationID + `","operation":"unknown","ownership":"retained"}` + "\n"
	appliedEvidence = `{"version":1,"generation":2,"operationId":"` + testOperationID + `","operation":"applied","ownership":"retained"}` + "\n"
)

// mutation is the canonical record stating operation and ownership: the
// pristine record context init writes for none and none, otherwise the record
// one publication after it. An operation or ownership no record states stays
// spelled out, so it reads as unsupported evidence.
func mutation(operation, ownership string) []byte {
	if operation == "none" && ownership == "none" {
		return []byte(pristineEvidence)
	}
	return []byte(`{"version":1,"generation":2,"operationId":"` + testOperationID + `","operation":"` + operation + `","ownership":"` + ownership + `"}` + "\n")
}

func mutationOf(evidence reconciliation.Evidence) []byte {
	return mutation(string(evidence.Operation), string(evidence.Ownership))
}
