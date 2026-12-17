package cli

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
)

// Proves: OS-56
func TestForgetListsRecordedConsumers(t *testing.T) {
	steps := []plan.Step{{ID: "Machine/a"}, {ID: "Machine/b"}}
	records := map[string]engine.Record{
		"Machine/a": {Receipts: []engine.Receipt{{Kind: "HostKey", UID: "key"}, {Kind: providers.ConsumerReceipt, Name: "satellite.example.test", UID: "0f0e0d0c-0b0a-4908-8706-050403020100"}}},
		"Machine/b": {Receipts: []engine.Receipt{{Kind: "HostKey", UID: "key"}}},
	}
	want := []string{"Machine/a subscription consumer 0f0e0d0c-0b0a-4908-8706-050403020100 at satellite.example.test"}
	if got := registrationsLeft(steps, records); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}
