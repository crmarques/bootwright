package operationstore

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func updatePlan(t *testing.T, ids ...string) reconciliation.Plan {
	t.Helper()
	applied := testPlan(t, ids...)
	definitions := make([]reconciliation.BlockDefinition, 0, len(applied.Blocks))
	for _, block := range applied.Blocks {
		definitions = append(definitions, block.BlockDefinition)
	}
	plan, err := reconciliation.NewPlan(reconciliation.Update, definitions)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func updateOperation(t *testing.T, id, over, prior string, plan reconciliation.Plan) Operation {
	t.Helper()
	operation := testOperation(t, plan)
	operation.ID = id
	member := &UpdateMember{Over: over, Prior: prior}
	for _, block := range plan.Blocks {
		member.Moves = append(member.Moves, UpdateMove{Step: block.ID, From: "bind-creator", To: "bind-" + block.ID, Secrets: []string{"ldap-bind"}})
		operation.Bindings = append(operation.Bindings, "bind-"+block.ID)
	}
	operation.Update = member
	return operation
}

func finishUpdate(t *testing.T, store *Store, update Operation, plan reconciliation.Plan) {
	t.Helper()
	ctx := context.Background()
	for _, block := range plan.Blocks {
		number, err := store.StartAttempt(ctx, update.ID, block.ID, testBuild)
		if err != nil {
			t.Fatal(diagnostics.Of(err))
		}
		if err := store.CompleteAttempt(ctx, update.ID, block.ID, number, reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone, json.RawMessage(`{}`)); err != nil {
			t.Fatal(diagnostics.Of(err))
		}
	}
}

func completedApply(t *testing.T, store *Store, id, predecessor string, blocks ...string) Operation {
	t.Helper()
	ctx := context.Background()
	if len(blocks) == 0 {
		blocks = []string{"alpha", "bravo"}
	}
	plan := testPlan(t, blocks...)
	operation := testOperation(t, plan)
	operation.ID, operation.Predecessor, operation.Bindings = id, predecessor, []string{"bind-creator"}
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	if err := registerFixture(store, ctx, operation, plan); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	stored, err := store.ReadOperation(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	stored.State = reconciliation.OperationDone
	if err := store.UpdateOperation(ctx, stored); err != nil {
		t.Fatal(err)
	}
	return stored
}

func TestAnUpdateRegistersBesideTheCurrentOperation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, area := newStore(t)
	applied := completedApply(t, store, "op-"+strings.Repeat("a1", 16), "")
	plan := updatePlan(t, "alpha", "bravo")
	update := updateOperation(t, "op-"+strings.Repeat("b1", 16), applied.ID, "", plan)
	if err := store.RegisterUpdate(ctx, update, plan); err != nil {
		t.Fatal(err)
	}
	fresh := New(area, area.logs, fixedClock())
	index, err := fresh.Index(ctx)
	if err != nil || index.Current != applied.ID || index.Update != update.ID {
		t.Fatalf("index = %+v (%v), want the apply current and the update its tip", index, err)
	}
	stored, err := fresh.ReadOperation(ctx, update.ID)
	update.OwnershipID, update.PreviousPublished = stored.OwnershipID, applied.ID
	if err != nil || !reflect.DeepEqual(stored, update) {
		t.Fatalf("update round trip = %+v (%v)", stored, err)
	}
	over, err := fresh.UpdatesOver(ctx)
	if err != nil || len(over[applied.ID]) != 1 || over[applied.ID][0].Operation.ID != update.ID || over[applied.ID][0].States["bravo"] != reconciliation.BlockPending {
		t.Fatalf("updates over = %+v (%v)", over, err)
	}
}

func TestARegistrationKilledBeforePublishingTheUpdateLeavesThePriorIndex(t *testing.T) {
	for _, target := range []string{"plan.json", "operation.json", "status.json", indexPath} {
		t.Run(target, func(t *testing.T) {
			ctx := t.Context()
			store, area := newStore(t)
			applied := completedApply(t, store, firstApply, "")
			plan := updatePlan(t, "alpha")
			update := updateOperation(t, secondApply, applied.ID, "", plan)
			killed := errors.New("update registration did not land")
			point := "write " + path.Join(update.ID, target)
			if target == indexPath {
				point = "replace " + indexPath
			}
			area.fail[point] = killed
			if err := store.RegisterUpdate(ctx, update, plan); !errors.Is(err, killed) {
				t.Fatalf("registering across %s returned %v, want the interruption", target, err)
			}
			delete(area.fail, point)
			recovered := New(area, area.logs, fixedClock())
			if index, err := recovered.Index(ctx); err != nil || index.Current != applied.ID || index.Update != "" {
				t.Fatalf("the incomplete registration published %+v (%v)", index, err)
			}
			if _, err := recovered.Reclaim(ctx); err != nil {
				t.Fatal(err)
			}
			if err := recovered.RegisterUpdate(ctx, update, plan); err != nil {
				t.Fatalf("registration did not recover after %s: %v", target, err)
			}
			if actual, err := recovered.ReadOperation(ctx, update.ID); err != nil || actual.Update == nil {
				t.Fatalf("the recovered registration = %+v (%v)", actual, err)
			}
		})
	}
}

func TestRegisterUpdateRefusesAMovedHeadOrTip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := newStore(t)
	applied := completedApply(t, store, "op-"+strings.Repeat("a2", 16), "")
	plan := updatePlan(t, "alpha")
	first := updateOperation(t, "op-"+strings.Repeat("b2", 16), applied.ID, "", plan)
	if err := store.RegisterUpdate(ctx, first, plan); err != nil {
		t.Fatal(err)
	}
	for name, update := range map[string]Operation{
		"a fork of the tip": updateOperation(t, "op-"+strings.Repeat("c2", 16), applied.ID, "", plan),
		"a head that moved": updateOperation(t, "op-"+strings.Repeat("d2", 16), "op-"+strings.Repeat("e2", 16), first.ID, plan),
		"no update member":  func() Operation { o := testOperation(t, plan); o.ID = "op-" + strings.Repeat("f2", 16); return o }(),
		"an apply as update": func() Operation {
			o := first
			o.ID, o.Verb = "op-"+strings.Repeat("a3", 16), reconciliation.Apply
			return o
		}(),
	} {
		if err := store.RegisterUpdate(ctx, update, plan); err == nil {
			t.Fatalf("%s registered", name)
		}
	}
	second := updateOperation(t, "op-"+strings.Repeat("b3", 16), applied.ID, first.ID, plan)
	if err := store.RegisterUpdate(ctx, second, plan); err == nil {
		t.Fatal("the next update registered while the tip had a step not done")
	}
	finishUpdate(t, store, first, plan)
	if err := store.RegisterUpdate(ctx, second, plan); err != nil {
		t.Fatalf("the next update after the tip = %v", err)
	}
	over, err := store.UpdatesOver(ctx)
	if err != nil || len(over[applied.ID]) != 2 || over[applied.ID][0].Operation.ID != first.ID || over[applied.ID][1].Operation.ID != second.ID {
		t.Fatalf("updates over = %+v (%v), want both oldest first", over, err)
	}
}

func TestAnUpdateRidesOnlyACompletedApplyOrADoneStagedDestroy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := newStore(t)
	plan := testPlan(t, "alpha")
	running := testOperation(t, plan)
	running.ID = "op-" + strings.Repeat("a4", 16)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	if err := registerFixture(store, ctx, running, plan); err != nil {
		t.Fatal(err)
	}
	update := updateOperation(t, "op-"+strings.Repeat("b4", 16), running.ID, "", updatePlan(t, "alpha"))
	if err := store.RegisterUpdate(ctx, update, updatePlan(t, "alpha")); err == nil {
		t.Fatal("an update rode a running apply")
	}
	if _, err := store.Register(ctx, update, updatePlan(t, "alpha")); err == nil {
		t.Fatal("an update registered as the current operation")
	}
}

func TestAFreshApplyKeepsOldUpdatesOutsideItsLineage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := newStore(t)
	applied := completedApply(t, store, "op-"+strings.Repeat("a5", 16), "")
	plan := updatePlan(t, "alpha")
	update := updateOperation(t, "op-"+strings.Repeat("b5", 16), applied.ID, "", plan)
	if err := store.RegisterUpdate(ctx, update, plan); err != nil {
		t.Fatal(err)
	}
	added := completedApply(t, store, "op-"+strings.Repeat("c5", 16), applied.ID, "charlie")
	if index, err := store.Index(ctx); err != nil || index.Current != added.ID || index.Update != update.ID {
		t.Fatalf("an additive apply moved the update tip: %+v (%v)", index, err)
	}
	fresh := completedApply(t, store, "op-"+strings.Repeat("d5", 16), "")
	if index, err := store.Index(ctx); err != nil || index.Current != fresh.ID || index.Update != update.ID {
		t.Fatalf("a fresh apply lost the update history: %+v (%v)", index, err)
	}
	if over, err := store.UpdatesOver(ctx); err != nil || len(over[applied.ID]) != 1 || len(over[fresh.ID]) != 0 {
		t.Fatalf("updates of the old and fresh apply = %+v (%v)", over, err)
	}
}

func TestCompactionIncludesTheCheckedUpdateSideChain(t *testing.T) {
	ctx := t.Context()
	store, area := newStore(t)
	applied := completedApply(t, store, firstApply, "")
	plan := updatePlan(t, "alpha")
	update := updateOperation(t, secondApply, applied.ID, "", plan)
	if err := store.RegisterUpdate(ctx, update, plan); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reclaim(ctx); err != nil {
		t.Fatal(err)
	}
	update, err := store.ReadOperation(ctx, update.ID)
	if err != nil {
		t.Fatalf("reclaim lost the newly indexed update: %v", err)
	}
	finishUpdate(t, store, update, plan)
	update.State = reconciliation.OperationDone
	if err := store.UpdateOperation(ctx, update); err != nil {
		t.Fatal(err)
	}
	applyPlan := testPlan(t, "alpha", "bravo")
	destroy, removal := removalOver(t, applyPlan, firstDestroy, applied.ID)
	destroy, err = store.Register(ctx, destroy, removal)
	if err != nil {
		t.Fatal(err)
	}
	runPass(t, store, area, destroy, removal, reconciliation.BlockDone)
	destroy.State = reconciliation.OperationDone
	if err := store.UpdateOperation(ctx, destroy); err != nil {
		t.Fatal(err)
	}
	summary := requireCompacted(t, store, Compaction{Through: destroy.ID})
	if summary.Operations != 3 || !slices.Contains(summary.Compacted, update.ID) {
		t.Fatalf("summary leaves out the completed side chain: %+v", summary)
	}
	if index, err := store.Index(ctx); err != nil || index.Update != "" || index.Current != "" {
		t.Fatalf("compacted update index = %+v (%v)", index, err)
	}
}

func TestAnUpdateRecordHoldsOnlyItsSideLink(t *testing.T) {
	t.Parallel()
	plan := updatePlan(t, "alpha", "bravo")
	valid := updateOperation(t, "op-"+strings.Repeat("a6", 16), "op-"+strings.Repeat("b6", 16), "", plan)
	if err := validateOperation(valid); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Operation){
		"a predecessor":         func(o *Operation) { o.Predecessor = "op-" + strings.Repeat("c6", 16) },
		"no member":             func(o *Operation) { o.Update = nil },
		"a binding no move":     func(o *Operation) { o.Bindings = append(o.Bindings, "bind-zulu") },
		"a move to its origin":  func(o *Operation) { o.Update.Moves[0].To = o.Update.Moves[0].From },
		"a step twice":          func(o *Operation) { o.Update.Moves[1].Step = o.Update.Moves[0].Step },
		"no Secret":             func(o *Operation) { o.Update.Moves[0].Secrets = nil },
		"unordered Secrets":     func(o *Operation) { o.Update.Moves[0].Secrets = []string{"b", "a"} },
		"itself as its head":    func(o *Operation) { o.Update.Over = o.ID },
		"its head as its prior": func(o *Operation) { o.Update.Prior = o.Update.Over },
	} {
		operation := valid
		data, _ := json.Marshal(valid.Update)
		operation.Update = &UpdateMember{}
		_ = json.Unmarshal(data, operation.Update)
		operation.Bindings = append([]string{}, valid.Bindings...)
		change(&operation)
		if err := validateOperation(operation); err == nil {
			t.Errorf("an update record with %s validated", name)
		}
	}
	applied := testOperation(t, testPlan(t, "alpha"))
	applied.Update = valid.Update
	if err := validateOperation(applied); err == nil {
		t.Error("an apply recorded an update member")
	}
}
