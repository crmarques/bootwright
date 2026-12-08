package reconciliation

import (
	"bytes"
	"math"
	"strings"
	"testing"
)

const mutationIntent = "op-00000000000000000000000000000001"

func TestMutationIntentDistinguishesRepeatedPublications(t *testing.T) {
	pristine := InitialMutationRecord()
	effect := Evidence{Operation: MutationPending, Ownership: OwnershipRetained}
	pending, err := pristine.Advance(mutationIntent, effect)
	if err != nil {
		t.Fatal(err)
	}
	reverted, err := pending.Advance(pristine.OperationID, pristine.Evidence())
	if err != nil {
		t.Fatal(err)
	}
	later, err := reverted.Advance(mutationIntent, effect)
	if err != nil {
		t.Fatal(err)
	}
	if !pristine.ImmediatelyPrecedes(pending) || !pending.ImmediatelyPrecedes(reverted) ||
		!reverted.ImmediatelyPrecedes(later) || pending.ImmediatelyPrecedes(later) ||
		pending.Evidence() != later.Evidence() || pending.OperationID != later.OperationID || pending == later {
		t.Fatalf("invalid mutation generations: %+v, %+v, %+v, %+v", pristine, pending, reverted, later)
	}
	data, err := pending.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if decoded, ok := ReadMutationRecord(data); !ok || decoded != pending {
		t.Fatalf("mutation intent did not round-trip: %+v, %t", decoded, ok)
	}
}

func TestMutationIntentRefusesFabricatedAndExhaustedGenerations(t *testing.T) {
	pristine := InitialMutationRecord()
	pending, err := pristine.Advance(mutationIntent, Evidence{Operation: MutationPending, Ownership: OwnershipRetained})
	if err != nil {
		t.Fatal(err)
	}
	data, err := pending.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for old, replacement := range map[string]string{
		`"generation":2`:                         `"generation":0`,
		`"version":1`:                            `"version":2`,
		`"operationId":"` + mutationIntent + `"`: `"operationId":""`,
		`"ownership":"retained"`:                 `"ownership":"retained","ownership":"retained"`,
		`"operation":"pending"`:                  `"operation":"unsupported"`,
	} {
		if _, ok := ReadMutationRecord(bytes.Replace(data, []byte(old), []byte(replacement), 1)); ok {
			t.Fatalf("mutation intent accepted %s", replacement)
		}
	}
	if _, err := pristine.Advance("op-"+strings.Repeat("A", 32), pending.Evidence()); err == nil {
		t.Fatal("mutation intent accepted an unqualified operation ID")
	}
	exhausted := pending
	exhausted.Generation = math.MaxUint64
	if _, err := exhausted.Advance(mutationIntent, pending.Evidence()); err == nil || exhausted.ImmediatelyPrecedes(pristine) {
		t.Fatal("mutation generation wrapped")
	}
}
