package lifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/custody"
)

const updatedSecret = "artifact-server-tls"

// trackVersions makes the binder pin versions, so an update can re-pin one.
func trackVersions(h *harness) {
	h.binder.versions = map[string]string{updatedSecret: "ver-1"}
}

func heldLineage(t *testing.T, h *harness) lineage {
	t.Helper()
	ctx := context.Background()
	store := h.service.store(h.workspace.view())
	current, plan := currentRecord(t, h)
	states, err := store.BlockStates(ctx, current.ID, plan)
	if err != nil {
		t.Fatal(err)
	}
	held, err := ownedLineage(ctx, store, lineageMember{operation: current, plan: plan, states: states})
	if err != nil {
		t.Fatalf("the held lineage: %+v", diagnostics.Of(err))
	}
	return held
}

// rideUpdate registers an update member over the current operation that moves
// each step to a binding re-pinning the updated Secret, and records the steps
// done as an update that placed them would.
func rideUpdate(t *testing.T, h *harness, steps, done []string) operationstore.Operation {
	t.Helper()
	operation, err := registerUpdate(t, h, steps, done)
	if err != nil {
		t.Fatalf("registering the update: %+v", diagnostics.Of(err))
	}
	return operation
}

func registerUpdate(t *testing.T, h *harness, steps, done []string) (operationstore.Operation, error) {
	t.Helper()
	ctx := context.Background()
	held := heldLineage(t, h)
	presents := held.presenting()
	head := held.head().operation
	index, err := h.service.store(h.workspace.view()).Index(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var definitions []reconciliation.BlockDefinition
	for _, definition := range held.definitions() {
		if slices.Contains(steps, definition.ID) {
			definition.Dependencies = slices.DeleteFunc(slices.Clone(definition.Dependencies), func(id string) bool { return !slices.Contains(steps, id) })
			definition.Prerequisites = nil
			definition.Hosts = nil
			definitions = append(definitions, definition)
		}
	}
	plan, err := reconciliation.NewPlan(reconciliation.Update, definitions)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := plan.Digest()
	if err != nil {
		t.Fatal(err)
	}
	h.binder.versions[updatedSecret] = fmt.Sprintf("ver-%d", len(h.binder.rebinds)+2)
	issued := map[string]string{}
	member := &operationstore.UpdateMember{Over: index.Current, Prior: index.Update}
	var bindings []string
	contracts := map[string]string{}
	for _, block := range plan.Blocks {
		from := presents.of(block.ID)
		if issued[from] == "" {
			binding, err := h.binder.Rebind(ctx, custody.RebindRequest{ContextName: testContextName, BindingID: from, Names: []string{updatedSecret}})
			if err != nil {
				t.Fatal(err)
			}
			issued[from] = binding.ID
		}
		member.Moves = append(member.Moves, operationstore.UpdateMove{Step: block.ID, From: from, To: issued[from], Secrets: []string{updatedSecret}})
		bindings = joinBindings(bindings, issued[from])
		for _, owner := range held.applies() {
			if fingerprint := owner.operation.Contracts[block.Implementation]; fingerprint != "" {
				contracts[block.Implementation] = fingerprint
			}
		}
	}
	slices.SortFunc(member.Moves, func(x, y operationstore.UpdateMove) int { return cmpString(x.Step, y.Step) })
	slices.Sort(bindings)
	operation := operationstore.Operation{
		Version: operationstore.OperationVersion, ID: fmt.Sprintf("op-%032x", len(h.binder.rebinds)+0xfeed0000), Verb: reconciliation.Update,
		Context: head.Context, Revision: head.Revision, PlanDigest: digest, AutomationDigest: head.AutomationDigest,
		Contracts: contracts, Executable: head.Executable, Closure: held.applies()[0].operation.Closure, Bindings: bindings,
		State: reconciliation.OperationRunning, Update: member, Created: head.Created, Updated: head.Created,
	}
	store := operationstore.New(h.workspace.area, h.workspace.logArea, func() time.Time { return time.Date(2026, 9, 12, 11, 0, 0, 0, time.UTC) })
	if err := store.RegisterUpdate(ctx, operation, plan); err != nil {
		return operationstore.Operation{}, err
	}
	for _, step := range done {
		block, _ := plan.Block(step)
		build := operationstore.Build{AutomationDigest: head.AutomationDigest, ContentDigest: block.ContentDigest, Executable: head.Executable}
		number, err := store.StartAttempt(ctx, operation.ID, step, build)
		if err != nil {
			t.Fatalf("starting the update of %s: %+v", step, diagnostics.Of(err))
		}
		if err := store.CompleteAttempt(ctx, operation.ID, step, number, reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone, json.RawMessage(`{"placed":true}`)); err != nil {
			t.Fatal(err)
		}
	}
	return operation, nil
}

func cmpString(x, y string) int {
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}

func movedTo(update operationstore.Operation, step string) string {
	for _, move := range update.Update.Moves {
		if move.Step == step {
			return move.To
		}
	}
	return ""
}

// Conflict 1: two holders present one binding; an update that moves one of
// them leaves the other presenting the creator's binding.
func TestTwoHoldersOfOneBindingMoveIndependently(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "bravo")
	trackVersions(h)
	completeApply(t, h)
	created := heldLineage(t, h).presenting().of("alpha")
	update := rideUpdate(t, h, []string{"alpha", "bravo"}, []string{"alpha"})
	presents := heldLineage(t, h).presenting()
	if presents.of("alpha") != movedTo(update, "alpha") || presents.of("bravo") != created {
		t.Fatalf("alpha presents %q and bravo %q, want alpha moved to %q and bravo still at %q", presents.of("alpha"), presents.of("bravo"), movedTo(update, "alpha"), created)
	}
	applied, _ := currentRecord(t, h)
	single, err := appliedPresenting(context.Background(), h.service.store(h.workspace.view()), applied)
	if err != nil || single.of("alpha") != movedTo(update, "alpha") || single.of("bravo") != created {
		t.Fatalf("the single apply's presenting = %+v (%v)", single, err)
	}
}

// The fold applies member i's rebinds, then the updates riding member i, in
// the order they were written: a later member's rebind of the moved binding
// reaches the moved step.
func TestAMovedStepFollowsALaterAccessRebind(t *testing.T) {
	t.Parallel()
	plan := func(ids ...string) reconciliation.Plan {
		var definitions []reconciliation.BlockDefinition
		for _, id := range ids {
			definitions = append(definitions, definition(id))
		}
		frozen, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
		if err != nil {
			t.Fatal(err)
		}
		return frozen
	}
	moved := operationstore.LineageUpdate{
		Operation: operationstore.Operation{Verb: reconciliation.Update, Bindings: []string{"bind-moved"},
			Update: &operationstore.UpdateMember{Moves: []operationstore.UpdateMove{{Step: "alpha", From: "bind-created", To: "bind-moved", Secrets: []string{updatedSecret}}}}},
		States: reconciliation.BlockStates{"alpha": reconciliation.BlockDone},
	}
	chain := lineage{
		{operation: operationstore.Operation{ID: "first", Verb: reconciliation.Apply, State: reconciliation.OperationDone, Bindings: []string{"bind-created"}},
			plan: plan("alpha"), states: reconciliation.BlockStates{"alpha": reconciliation.BlockDone}, updates: []operationstore.LineageUpdate{moved}},
		{operation: operationstore.Operation{ID: "second", Verb: reconciliation.Apply, State: reconciliation.OperationDone, Predecessor: "first",
			Bindings: []string{"bind-own", "bind-rebound"}, Rebound: map[string]string{"bind-moved": "bind-rebound"}},
			plan: plan("bravo"), states: reconciliation.BlockStates{"bravo": reconciliation.BlockDone}},
	}
	if presents := chain.presenting(); presents.of("alpha") != "bind-rebound" {
		t.Fatalf("alpha presents %q, want the later rebind of its moved binding", presents.of("alpha"))
	}
	unfinished := moved
	unfinished.States = reconciliation.BlockStates{"alpha": reconciliation.BlockUnknown}
	chain[0].updates = []operationstore.LineageUpdate{unfinished}
	if presents := chain.presenting(); presents.of("alpha") != "bind-created" {
		t.Fatalf("alpha presents %q before its update is recorded done, want the creator's binding", presents.of("alpha"))
	}
}

func TestAMovedBindingIsHeldAsEffectMaterial(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "bravo")
	trackVersions(h)
	completeApply(t, h)
	update := rideUpdate(t, h, []string{"alpha"}, nil)
	holds, err := h.service.SecretHolds(context.Background(), testContextName)
	if err != nil {
		t.Fatal(err)
	}
	for _, hold := range holds.Bindings {
		if hold.Binding == movedTo(update, "alpha") {
			if !slices.Contains(hold.Secrets, updatedSecret) || hold.Operation != "the update "+update.ID+" (running)" {
				t.Fatalf("the moved binding is held as %+v", hold)
			}
			return
		}
	}
	t.Fatalf("the moved binding %s is not held: %+v", movedTo(update, "alpha"), holds.Bindings)
}

// Every read of the bindings a single apply holds names the bindings an
// update issued, and a whole removal releases them.
func TestEveryLineageBindingReadNamesTheUpdateBindings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha", "bravo")
	trackVersions(h)
	completeApply(t, h)
	update := rideUpdate(t, h, []string{"alpha"}, []string{"alpha"})
	moved := movedTo(update, "alpha")
	store := h.service.store(h.workspace.view())
	applied, frozen := currentRecord(t, h)
	scope, err := removalOver(ctx, store, applied, frozen, frozen)
	if err != nil || !slices.Contains(scope.release, moved) || scope.presents.of("alpha") != moved {
		t.Fatalf("a whole removal releases %v and presents alpha %q (%v), want the update's %s", scope.release, scope.presents.of("alpha"), err, moved)
	}
	held, err := lineageBindings(ctx, store, applied.ID)
	if err != nil || !slices.Contains(held, moved) {
		t.Fatalf("the lineage of the single apply holds %v (%v), want the update's %s", held, err, moved)
	}
	if source, err := sourceBindings(ctx, store, applied.ID); err != nil || !slices.Contains(source, moved) {
		t.Fatalf("a removal continued over the single apply releases %v (%v), want the update's %s", source, err, moved)
	}
	if err := destroyWith(h); err != nil || !slices.Contains(h.binder.released, moved) {
		t.Fatalf("the whole destroy released %v (%+v), not the update's binding %s", h.binder.released, diagnostics.Of(err), moved)
	}
}

// A lineage of an apply and its addition holds the bindings of an update
// riding its head, done or not, so a whole destroy releases them.
func TestALineageHoldsTheBindingsOfAnUpdateRidingItsHead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := additiveBindingFixture(t, nil)
	f.binder.versions[updatedSecret] = "ver-1"
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"), secretObject(addonSecret, "file:one"))
	_, head := addedHead(t, f)
	unfinished := movedTo(rideUpdate(t, f.harness, []string{"addon-nmstate"}, nil), "addon-nmstate")
	if unfinished == "" || unfinished == head {
		t.Fatalf("the update issued %q over the addition's binding %s", unfinished, head)
	}
	applied, _ := currentRecord(t, f.harness)
	held, err := lineageBindings(ctx, f.service.store(f.workspace.view()), applied.ID)
	if err != nil || !slices.Contains(held, unfinished) {
		t.Fatalf("the lineage holds %v (%v), want the unfinished update's %s", held, err, unfinished)
	}
	if err := destroyWith(f.harness); err != nil || !slices.Contains(f.binder.released, unfinished) {
		t.Fatalf("the whole destroy released %v (%+v), not the unfinished update's binding %s", f.binder.released, diagnostics.Of(err), unfinished)
	}
}

// A restore and a status read fold the updates that ride the operation they
// read, as every lineage load does.
func TestARestoreAndAStatusReadFoldTheUpdateMoves(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newPlannedHarness(t, chainedDefinitions())
	trackVersions(h)
	completeApply(t, h)
	single := rideUpdate(t, h, []string{"alpha"}, []string{"alpha"})
	store := h.service.store(h.workspace.view())
	reopened, err := frozenReopenOf(ctx, store, h.service.capabilities)
	if err != nil || !slices.Contains(reopened.bindings(), movedTo(single, "alpha")) {
		t.Fatalf("status reopens %v (%v), want the update's %s", reopened.bindings(), err, movedTo(single, "alpha"))
	}
	stagedDestroy(t, h, reconciliation.StageClusters)
	removal, _ := currentRecord(t, h)
	update := rideUpdate(t, h, []string{"alpha"}, []string{"alpha"})
	var restored restorePlan
	err = h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		var err error
		restored, err = h.service.serving(command{}).decider(nil).planRestore(ctx, view, h.service.store(view), removal)
		return err
	})
	if err != nil || restored.chain.presenting().of("alpha") != movedTo(update, "alpha") {
		t.Fatalf("the restore presents alpha %q (%+v), want the update's %s", restored.chain.presenting().of("alpha"), diagnostics.Of(err), movedTo(update, "alpha"))
	}
}

// The fold reads moves in record order and completion from block records,
// so one update at a time: no update registers beside an unfinished one, and
// no apply decision or Secret rebind starts while one rides the current
// operation.
func TestAnUnfinishedUpdateHoldsBackEveryLaterMember(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "bravo")
	trackVersions(h)
	completeApply(t, h)
	unfinished := rideUpdate(t, h, []string{"alpha"}, nil)
	if _, err := registerUpdate(t, h, []string{"bravo"}, nil); err == nil {
		t.Fatal("an update registered beside an unfinished one")
	}
	for name, run := range map[string]func() error{
		"apply preview": func() error {
			_, err := dryRunApply(h)
			return err
		},
		"rebind": func() error { return destroyWith(h, RebindAuthorization+updatedSecret) },
	} {
		reported := diagnostics.Of(run())
		if len(reported) != 1 || reported[0].Code != engineUpdateUnfinished.Code || !strings.Contains(reported[0].Message, unfinished.ID) {
			t.Fatalf("the %s beside the unfinished update reported %+v", name, reported)
		}
	}
	head, _ := currentRecord(t, h)
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("an apply whose capability cannot run the unfinished update went on")
	}
	if current, _ := currentRecord(t, h); current.ID != head.ID {
		t.Fatalf("an apply beside the unfinished update registered %s", current.ID)
	}
	if _, states := updateMember(t, h); states.Of("alpha") != reconciliation.BlockPending {
		t.Fatalf("an update this build cannot run left alpha %s, want it pending", states.Of("alpha"))
	}
	if err := destroyWith(h); err != nil {
		t.Fatalf("a destroy beside the unfinished update: %+v", diagnostics.Of(err))
	}
}

func TestSuspensionReadsFailClosedThroughEveryStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha")
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "alpha"}}
	if record, err := readSuspension(ctx, struct{ recordReader }{}, "op", block); err == nil || record != nil {
		t.Fatalf("a store that cannot read suspensions read %+v (%v)", record, err)
	}
	once := indexOnceStore{OperationStore: h.service.store(h.workspace.view()), once: &onceIndex{}}
	if record, err := readSuspension(ctx, once, "op-00000000000000000000000000000001", block); err != nil || record != nil {
		t.Fatalf("the one-read decision store read %+v (%+v), want no suspension", record, diagnostics.Of(err))
	}
}

// Conflict 2: an update rides a done staged destroy beside the index's
// current operation, so the context stays trimmed and the next apply still
// restores what the staged destroy took back.
func TestAnUpdateOverATrimmedContextLeavesItTrimmedAndRestorable(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	trackVersions(h)
	applied := completeApply(t, h)
	stagedDestroy(t, h, reconciliation.StageClusters)
	removal, _ := currentRecord(t, h)
	update := rideUpdate(t, h, []string{"alpha"}, []string{"alpha"})
	if current, _ := currentRecord(t, h); current.ID != removal.ID {
		t.Fatalf("the update made %s current, want the staged destroy %s", current.ID, removal.ID)
	}
	h.capability.applies = nil
	result := restoreWith(t, h)
	restoring, plan := currentRecord(t, h)
	if restoring.Predecessor != applied || restoring.Restores != removal.ID || !slices.Equal(planIDs(plan), []string{"charlie"}) || result.Receipt.State != "done" {
		t.Fatalf("the apply after the update recorded %+v over %v (%+v)", restoring, planIDs(plan), result.Receipt)
	}
	if presents := heldLineage(t, h).presenting(); presents.of("alpha") != movedTo(update, "alpha") {
		t.Fatalf("the restored lineage presents alpha %q, want the update's %q", presents.of("alpha"), movedTo(update, "alpha"))
	}
}
