package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const foreignOperation = "op-01010101010101010101010101010101"

func foreignSession(t *testing.T, state string) (*harness, invocation, reconciliation.Block, BlockEvidence, func() []string, engine) {
	t.Helper()
	ctx := context.Background()
	h, machine, driven := keptMachineHarness(t, `{"name":"base"}`, `{"credentialsRef":"bmc","name":"cluster"}`)
	h.capability.access = map[string][]string{"cluster": {"bmc"}}
	completeApply(t, h)
	stagedDestroy(t, h, reconciliation.StageClusters)
	h.capability.definitions[1].Dependencies = []string{"base", "node-a"}
	restoreWith(t, h)
	restoring, _ := currentRecord(t, h)
	store := storeOf(h)
	run := invocation{tx: namedTransaction{name: testContextName}, operation: restoring, store: store}
	block, managed, err := h.service.machineBlock(ctx, run, "node-a")
	if err != nil || !managed {
		t.Fatalf("the lineage holds no Machine block of node-a (%v)", err)
	}
	if _, err := store.ReadPowerIntents(ctx); err != nil {
		t.Fatal(err)
	}
	left := operationstore.PowerIntent{Block: block, Found: operationstore.PowerFoundOff, Machine: "node-a", Operation: foreignOperation, Step: "retire"}
	if err := store.PublishPowerIntents(ctx, operationstore.PowerIntents{Version: operationstore.PowerIntentsVersion, Intents: []operationstore.PowerIntent{left}}); err != nil {
		t.Fatal(err)
	}
	served := h.service.serving(command{})
	if run.power, err = served.openPowerSessions(ctx, run, operationPlan{fresh: true, verb: reconciliation.Apply}, reconciliation.BlockStates{}, nil); err != nil || !run.power.foreign["node-a"] {
		t.Fatalf("the unread intent is not foreign (%v)", err)
	}
	machine.set(state)
	driven()
	step := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "addon", Inverse: &reconciliation.Inverse{Hosts: []reconciliation.HostNeed{{Machine: "node-a", Power: reconciliation.PowerOn}}}}}
	proof := BlockEvidence{Block: reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: block}}}
	return h, run, step, proof, driven, served
}

func intentsOf(t *testing.T, store *operationstore.Store) []operationstore.PowerIntent {
	t.Helper()
	recorded, err := store.ReadPowerIntents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return recorded.Intents
}

// OD55: a fresh flow that needs on a Machine another operation's open intent
// names, and reads it on, refuses lifecycle.start-power naming that operation;
// it never powers the Machine, at the step or at its exit, and leaves the
// foreign intent as it found it.
func TestAForeignIntentOnAMachineReadOnRefusesAndIsNeverPutBack(t *testing.T) {
	t.Parallel()
	h, run, step, proof, driven, served := foreignSession(t, Live)
	err := h.service.acquire(context.Background(), run, step, onRows(step), "node-a", proof)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != startPowerRefused.Code || !strings.Contains(reported[0].Message, foreignOperation) || !strings.Contains(reported[0].Remediation, "machine stop") {
		t.Fatalf("the foreign intent read on returned %+v", reported)
	}
	if left := served.closeSessions(context.Background(), run); left != nil {
		t.Fatalf("the exit reported a foreign intent as its own: %+v", diagnostics.Of(left))
	}
	if got := driven(); len(got) != 0 {
		t.Fatalf("the flow drove a Machine another operation's intent names: %v", got)
	}
	if intents := intentsOf(t, storeOf(h)); len(intents) != 1 || intents[0].Operation != foreignOperation {
		t.Fatalf("the foreign intent moved: %+v", intents)
	}
}

// OD55: a fresh flow that needs on a Machine another operation's open intent
// names, and reads it off, takes the intent over under its own operation and
// step before it starts the Machine, names the takeover in its warnings and
// returns the Machine off at its exit.
func TestAForeignIntentOnAMachineReadOffIsTakenOverBeforeTheStart(t *testing.T) {
	t.Parallel()
	h, run, step, proof, driven, served := foreignSession(t, Quiescent)
	store := storeOf(h)
	var during []operationstore.PowerIntent
	h.reconfigure(func(c *TestConfig) {
		drive := c.Options.DriveMachine
		c.Options.DriveMachine = func(ctx context.Context, execution Execution, evidence BlockEvidence, on bool) error {
			if on {
				during = intentsOf(t, store)
			}
			return drive(ctx, execution, evidence, on)
		}
	})
	if err := h.service.acquire(context.Background(), run, step, onRows(step), "node-a", proof); err != nil {
		t.Fatalf("the takeover: %+v", diagnostics.Of(err))
	}
	if len(during) != 1 || during[0].Operation != run.operation.ID || during[0].Step != "addon" {
		t.Fatalf("the start ran under the intents %+v, want this operation's", during)
	}
	warnings := run.power.takenWarnings()
	if len(warnings) != 1 || warnings[0].Code != powerIntentTakenOver.Code || !strings.Contains(warnings[0].Message, foreignOperation) || !strings.Contains(warnings[0].Message, "returns it off") {
		t.Fatalf("the takeover warnings = %+v", warnings)
	}
	if left := served.closeSessions(context.Background(), run); left != nil {
		t.Fatalf("the put-back: %+v", diagnostics.Of(left))
	}
	if got := driven(); !slices.Equal(got, []string{"on:first"}) || len(intentsOf(t, store)) != 0 {
		t.Fatalf("drove %v, left the intents %+v", got, intentsOf(t, store))
	}
}

// A takeover of a Machine the plan keeps on drops the foreign intent and adds
// none, so its warning says this operation keeps the Machine on, never that
// it returns it off.
func TestATakeoverOfAKeptOnMachineWordsItsWarningFromTheSameDecision(t *testing.T) {
	t.Parallel()
	h, run, step, proof, _, _ := foreignSession(t, Quiescent)
	run.power.keptOn["node-a"] = true
	if err := h.service.acquire(context.Background(), run, step, onRows(step), "node-a", proof); err != nil {
		t.Fatalf("the takeover: %+v", diagnostics.Of(err))
	}
	warnings := run.power.takenWarnings()
	if len(warnings) != 1 || !strings.Contains(warnings[0].Message, "keeps it on") || strings.Contains(warnings[0].Message, "returns it off") {
		t.Fatalf("the kept-on takeover warnings = %+v", warnings)
	}
}
