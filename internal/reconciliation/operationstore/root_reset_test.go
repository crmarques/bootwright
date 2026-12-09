package operationstore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestARootResetRecordKilledBeforeItLandsIsRecordedByTheRepeat(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	if err := registerFixture(store, ctx, operation, plan); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartAttempt(ctx, operation.ID, "alpha", testBuild); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteAttempt(ctx, operation.ID, "alpha", 1, reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone, json.RawMessage(`{"root":"applied"}`)); err != nil {
		t.Fatal(err)
	}
	removal, evidence := "op-"+strings.Repeat("d", 32), json.RawMessage(`{"root":"reset"}`)
	target := operation.ID + "/blocks/alpha/root-reset-000001.json"
	area.fail["write "+target] = errors.New("killed")
	if err := store.RecordRootReset(ctx, operation.ID, "alpha", removal, "machines", evidence); err == nil {
		t.Fatal("a root reset record whose write was killed reported success")
	}
	if held, err := store.RootResets(ctx, operation.ID, "alpha"); err != nil || len(held) != 0 {
		t.Fatalf("a killed root reset record reads %+v (%v)", held, err)
	}
	delete(area.fail, "write "+target)
	if err := store.RecordRootReset(ctx, operation.ID, "alpha", removal, "machines", evidence); err != nil {
		t.Fatal(err)
	}
	if held, err := store.RootResets(ctx, operation.ID, "alpha"); err != nil || len(held) != 1 || string(held[0].Evidence) != string(evidence) {
		t.Fatalf("the repeat recorded %+v (%v)", held, err)
	}
}

func TestARootResetIsRecordedOnceInOrderAgainstADoneBlock(t *testing.T) {
	ctx := context.Background()
	store, _ := newStore(t)
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	if err := registerFixture(store, ctx, operation, plan); err != nil {
		t.Fatal(err)
	}
	removal, other := "op-"+strings.Repeat("d", 32), "op-"+strings.Repeat("e", 32)
	first, second := json.RawMessage(`{"root":"first"}`), json.RawMessage(`{"root":"second"}`)
	if err := store.RecordRootReset(ctx, operation.ID, "alpha", removal, "machines", first); err == nil {
		t.Fatal("a root reset was recorded against a block that never applied")
	}
	if _, err := store.StartAttempt(ctx, operation.ID, "alpha", testBuild); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteAttempt(ctx, operation.ID, "alpha", 1, reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone, json.RawMessage(`{"root":"applied"}`)); err != nil {
		t.Fatal(err)
	}
	if held, err := store.RootResets(ctx, operation.ID, "alpha"); err != nil || len(held) != 0 {
		t.Fatalf("a block no removal reset reads %v (%v)", held, err)
	}
	for _, record := range []struct {
		removal  string
		evidence json.RawMessage
	}{{removal, first}, {removal, first}, {other, second}} {
		if err := store.RecordRootReset(ctx, operation.ID, "alpha", record.removal, "machines", record.evidence); err != nil {
			t.Fatalf("recording the root reset of %s: %v", record.removal, err)
		}
	}
	if err := store.RecordRootReset(ctx, operation.ID, "alpha", removal, "machines", second); err == nil {
		t.Fatal("a step's recorded root reset was replaced by different evidence")
	}
	held, err := store.RootResets(ctx, operation.ID, "alpha")
	if err != nil || len(held) != 2 || held[0].Removal != removal || string(held[0].Evidence) != string(first) || held[1].Number != 2 ||
		held[1].Removal != other || string(held[1].Evidence) != string(second) {
		t.Fatalf("the root resets read %+v (%v)", held, err)
	}
}
