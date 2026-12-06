package reconciliation

import "testing"

func TestEvidenceOwedIsTheFinalizationReading(t *testing.T) {
	t.Parallel()
	states := []OperationState{OperationRunning, OperationPaused, OperationFailed, OperationUnknown, OperationDone}
	for _, verb := range []Verb{Apply, Destroy} {
		for _, staged := range []bool{false, true} {
			if staged && verb != Destroy {
				continue
			}
			for _, held := range []Verb{Apply, Destroy} {
				for _, state := range states {
					for _, heldStaged := range []bool{false, true} {
						if heldStaged && held != Destroy {
							continue
						}
						evidence, err := EvidenceFor(held, state, heldStaged)
						if err != nil {
							t.Fatal(err)
						}
						data, err := evidence.Bytes()
						if err != nil {
							t.Fatal(err)
						}
						implied, _ := EvidenceFor(verb, OperationDone, staged)
						owed, err := EvidenceOwed(verb, staged, data)
						if err != nil || owed != (evidence != implied) {
							t.Fatalf("%s staged=%t over %s %s staged=%t evidence: owed %t (%v)", verb, staged, held, state, heldStaged, owed, err)
						}
					}
				}
			}
		}
	}
	if _, err := EvidenceOwed("restore", false, nil); err == nil {
		t.Fatal("an unrecognized verb owes no finalization")
	}
}
