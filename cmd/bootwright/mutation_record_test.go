package main

import (
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const testMutationOperation = "op-00112233445566778899aabbccddeeff"

// mutationRecord is the canonical record, one generation after a freshly
// initialized context's, stating evidence for the operation it names.
func mutationRecord(t testing.TB, operation string, evidence reconciliation.Evidence) []byte {
	t.Helper()
	record, err := reconciliation.InitialMutationRecord().Advance(operation, evidence)
	if err != nil {
		t.Fatal(err)
	}
	data, err := record.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// retainedRecord is mutationRecord for a retained state, named by its operation.
func retainedRecord(t testing.TB, state reconciliation.MutationOperation) []byte {
	t.Helper()
	return mutationRecord(t, testMutationOperation, reconciliation.Evidence{Operation: state, Ownership: reconciliation.OwnershipRetained})
}

func failedRecord(t testing.TB) []byte  { return retainedRecord(t, reconciliation.MutationFailed) }
func appliedRecord(t testing.TB) []byte { return retainedRecord(t, reconciliation.MutationApplied) }
