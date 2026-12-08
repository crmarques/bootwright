package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// A fresh flow closes only the intents of Machines its entry proved off: a
// scoped preparation that never read a Machine another command left on keeps
// that Machine's intent, so a later command does not take it as found on.
func TestAFreshFlowKeepsTheIntentOfAMachineItsEntryDidNotRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t)
	store := storeOf(h)
	intents := operationstore.PowerIntents{Version: operationstore.PowerIntentsVersion, Intents: []operationstore.PowerIntent{
		{Machine: "left-on", Operation: "op-01010101010101010101010101010101", Step: "retire", Block: "left-on", Found: "off"},
		{Machine: "proved", Operation: "op-01010101010101010101010101010101", Step: "retire", Block: "proved", Found: "off"},
	}}
	if _, err := store.ReadPowerIntents(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.PublishPowerIntents(ctx, intents); err != nil {
		t.Fatal(err)
	}
	proved := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "proved", Kind: "Machine", Object: "proved"}}
	decided := operationPlan{fresh: true, verb: reconciliation.Apply, entry: []reconciliation.Block{proved}}
	sessions, err := Service{}.serving(command{}).openPowerSessions(ctx, invocation{store: store}, decided, reconciliation.BlockStates{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := store.ReadPowerIntents(ctx)
	var open []string
	for _, intent := range recorded.Intents {
		open = append(open, intent.Machine)
	}
	if err != nil || !slices.Equal(open, []string{"left-on"}) {
		t.Fatalf("the fresh flow left the intents %v (%v), want only the unread Machine's", open, err)
	}
	if sessions.machines["left-on"] != nil {
		t.Fatal("the fresh flow adopted an intent whose Machine its plan does not hold")
	}
}
