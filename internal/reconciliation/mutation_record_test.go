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

func TestMutationRecordAdmissionOverUnreadableBytesStartsAfterTheInitialGeneration(t *testing.T) {
	initial := InitialMutationRecord()
	second, err := initial.Advance(mutationIntent, Evidence{Operation: MutationPending, Ownership: OwnershipRetained})
	if err != nil {
		t.Fatal(err)
	}
	third, err := second.Advance(mutationIntent, Evidence{Operation: MutationApplied, Ownership: OwnershipRetained})
	if err != nil {
		t.Fatal(err)
	}
	encode := func(record MutationRecord) []byte {
		data, err := record.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for name, held := range map[string][]byte{"absent": nil, "garbled": []byte("not a record\n"), "old format": []byte(`{"version":1,"operation":"pending","ownership":"retained"}` + "\n")} {
		if !AdmitsMutationRecord(held, encode(second)) {
			t.Errorf("%s evidence refused the record after the initial generation", name)
		}
		for refused, record := range map[string]MutationRecord{"the initial generation": initial, "a skipped generation": third} {
			if AdmitsMutationRecord(held, encode(record)) {
				t.Errorf("%s evidence admitted %s", name, refused)
			}
		}
		if AdmitsMutationRecord(held, []byte("not a record\n")) {
			t.Errorf("%s evidence admitted an unreadable record", name)
		}
	}
	if !AdmitsMutationRecord(encode(second), encode(third)) || AdmitsMutationRecord(encode(second), encode(second)) || AdmitsMutationRecord(encode(second), encode(initial)) {
		t.Error("a held record admits exactly the next generation")
	}
}
