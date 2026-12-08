package operationstore

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func renewalPlan(t *testing.T) reconciliation.Plan {
	t.Helper()
	definition := func(id string) reconciliation.BlockDefinition {
		return reconciliation.BlockDefinition{ID: id, Description: "prove " + id, Stage: reconciliation.StageClusters, Impacts: []string{"boot " + id},
			Groups: []reconciliation.Group{{ID: "boot", Description: "boot it", Machines: []string{id}}},
			Kind:   "Machine", Object: id, Implementation: "os-disk-discovery-v1", ContentDigest: strings.Repeat("a", 64), Request: json.RawMessage(`{"name":"` + id + `"}`)}
	}
	preflight, install := definition("preflight"), definition("install")
	preflight.ProofWindow = &reconciliation.ProofWindow{Dependent: "install", LifetimeSeconds: 3600}
	install.Dependencies, install.Exclusive = []string{"preflight"}, []string{"bmc-media"}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{preflight, install})
	if err != nil {
		t.Fatalf("planning: %v", diagnostics.Of(err))
	}
	return plan
}

// renewalStore registers the plan under an open invocation, proves the
// preflight and starts the installation's attempt.
func renewalStore(t *testing.T) (context.Context, *Store, *memoryArea, Operation) {
	t.Helper()
	ctx := context.Background()
	store, area := newStore(t)
	plan := renewalPlan(t)
	applied := testOperation(t, plan)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	sequence, err := store.AdmitApplyInvocation(ctx, ApplyInvocation{Revision: applied.Revision, EntryPoint: "apply"}, applied, plan, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx = WithApplyInvocation(ctx, sequence)
	if _, err := store.Register(ctx, applied, plan); err != nil {
		t.Fatalf("registering: %v", diagnostics.Of(err))
	}
	if _, err := store.StartAttempt(ctx, applied.ID, "preflight", testBuild); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteAttempt(ctx, applied.ID, "preflight", 1, reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone, json.RawMessage(`{"booted":true}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartAttempt(ctx, applied.ID, "install", testBuild); err != nil {
		t.Fatal(err)
	}
	return ctx, store, area, applied
}

func states(t *testing.T, ctx context.Context, store *Store, id string) map[string]reconciliation.BlockState {
	t.Helper()
	read := map[string]reconciliation.BlockState{}
	for _, block := range []string{"preflight", "install"} {
		record, err := store.Block(ctx, id, block)
		if err != nil {
			t.Fatal(err)
		}
		read[block] = record.State
	}
	return read
}

// A renewal ends the dependent's attempt with no effect, names the renewed
// proofs on it, returns both to pending and counts itself in the invocation's
// receipt; the plan, the attempt and the receipt match their goldens.
func TestARenewalEndsTheAttemptReturnsItsProofsAndCountsItself(t *testing.T) {
	ctx, store, area, applied := renewalStore(t)
	matchesGolden(t, "plan-proof-window", area.files[path.Join(applied.ID, "plan.json")], true)
	renewed, err := store.RenewProofWindow(ctx, applied.ID, "install", 1, []string{"preflight"})
	if err != nil || !renewed {
		t.Fatalf("renewal = %t (%v)", renewed, diagnostics.Of(err))
	}
	matchesGolden(t, "attempt-renewed", area.files[path.Join(applied.ID, "blocks", "install", "attempt-000001.json")], true)
	matchesGolden(t, "apply-invocations-renewed", area.files[ApplyInvocationRecordPath], true)
	attempt, err := store.Attempt(ctx, applied.ID, "install", 1)
	if err != nil || attempt.Outcome != reconciliation.OutcomeFailed || attempt.Effect != reconciliation.EffectNoEffect || !slices.Equal(attempt.Renewed, []string{"preflight"}) {
		t.Fatalf("renewed attempt = %+v (%v)", attempt, err)
	}
	if got := states(t, ctx, store, applied.ID); got["preflight"] != reconciliation.BlockPending || got["install"] != reconciliation.BlockPending {
		t.Fatalf("states after the renewal = %v", got)
	}
}

// Once the invocation spent its budget, a renewal writes nothing.
func TestARenewalPastTheBudgetWritesNothing(t *testing.T) {
	ctx, store, area, applied := renewalStore(t)
	history, expected, err := store.readInvocations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	history.Receipts[0].Renewals = MaxProofRenewals
	data, err := encode(history, MaxInvocationHistoryBytes)
	if err != nil || len(data) != len(expected) {
		t.Fatalf("spent ledger = %d bytes (%v)", len(data), err)
	}
	area.files[ApplyInvocationRecordPath] = data
	before := cloneFiles(area.files)
	renewed, err := store.RenewProofWindow(ctx, applied.ID, "install", 1, []string{"preflight"})
	if err != nil || renewed {
		t.Fatalf("renewal past the budget = %t (%v)", renewed, err)
	}
	if !equalFiles(before, area.files) {
		t.Fatal("a renewal past the budget wrote a record")
	}
}

// A renewal names only done proofs, apart from its dependent, in order.
func TestARenewalRefusesAProofThatIsNotDone(t *testing.T) {
	ctx, store, _, applied := renewalStore(t)
	for _, proofs := range [][]string{nil, {"install"}, {"preflight", "preflight"}, {"missing"}} {
		if _, err := store.RenewProofWindow(ctx, applied.ID, "install", 1, proofs); err == nil {
			t.Errorf("a renewal of %v was admitted", proofs)
		}
	}
}

// A cut after the attempt record commits the renewal leaves the dependent
// running; its roll-forward finishes the renewal.
func TestARenewalCutAfterItsCommitRollsForward(t *testing.T) {
	ctx, store, area, applied := renewalStore(t)
	state := path.Join(applied.ID, "blocks", "preflight", "state.json")
	area.fail["replace "+state] = errors.New("cut")
	if _, err := store.RenewProofWindow(ctx, applied.ID, "install", 1, []string{"preflight"}); err == nil {
		t.Fatal("the cut renewal completed")
	}
	delete(area.fail, "replace "+state)
	fresh := New(area, area.logs, fixedClock())
	if got := states(t, ctx, fresh, applied.ID); got["preflight"] != reconciliation.BlockDone || got["install"] != reconciliation.BlockRunning {
		t.Fatalf("states after the cut = %v", got)
	}
	rolled, moved, err := fresh.RollForward(ctx, applied.ID, "install")
	if err != nil || !moved || rolled != reconciliation.BlockPending {
		t.Fatalf("roll-forward = %s %t (%v)", rolled, moved, err)
	}
	if got := states(t, ctx, fresh, applied.ID); got["preflight"] != reconciliation.BlockPending || got["install"] != reconciliation.BlockPending {
		t.Fatalf("states after the roll-forward = %v", got)
	}
}

func cloneFiles(files map[string][]byte) map[string][]byte {
	copied := make(map[string][]byte, len(files))
	for name, data := range files {
		copied[name] = slices.Clone(data)
	}
	return copied
}

func equalFiles(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for name, data := range a {
		if string(b[name]) != string(data) {
			return false
		}
	}
	return true
}
