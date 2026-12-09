package operationstore

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"sync"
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
	install.Dependencies, install.Exclusive = []string{"preflight"}, []string{"bmc-media:bmc.example.test:443"}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{preflight, install})
	if err != nil {
		t.Fatalf("planning: %v", diagnostics.Of(err))
	}
	return plan
}

// renewalStore registers an apply, proves the preflight, and starts the
// installation's attempt under one invocation's budget.
func renewalStore(t *testing.T) (context.Context, *Store, *memoryArea, Operation) {
	t.Helper()
	ctx := WithProofRenewalBudget(context.Background())
	store, area := newStore(t)
	plan := renewalPlan(t)
	applied := testOperation(t, plan)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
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
// proofs on it, and returns both to pending. The plan and the attempt match
// their goldens.
func TestARenewalEndsTheAttemptAndReturnsItsProofs(t *testing.T) {
	ctx, store, area, applied := renewalStore(t)
	matchesGolden(t, "plan-proof-window", area.files[path.Join(applied.ID, "plan.json")], true)
	renewed, err := store.RenewProofWindow(ctx, applied.ID, "install", 1, []string{"preflight"})
	if err != nil || !renewed {
		t.Fatalf("renewal = %t (%v)", renewed, diagnostics.Of(err))
	}
	matchesGolden(t, "attempt-renewed", area.files[path.Join(applied.ID, "blocks", "install", "attempt-000001.json")], true)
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
	for range MaxProofRenewals {
		if granted, err := reserveProofRenewal(ctx); err != nil || !granted {
			t.Fatalf("spend renewal budget = %t (%v)", granted, err)
		}
	}
	before := cloneFiles(area.files)
	renewed, err := store.RenewProofWindow(ctx, applied.ID, "install", 1, []string{"preflight"})
	if err != nil || renewed {
		t.Fatalf("renewal past the budget = %t (%v)", renewed, err)
	}
	if !equalFiles(before, area.files) {
		t.Fatal("a renewal past the budget wrote a record")
	}
}

func TestConcurrentProofRenewalsShareOneApplyBudget(t *testing.T) {
	ctx := WithProofRenewalBudget(t.Context())
	const workers = 16
	grants := make(chan bool, workers)
	var workersDone sync.WaitGroup
	for range workers {
		workersDone.Go(func() {
			granted, err := reserveProofRenewal(context.WithoutCancel(ctx))
			if err != nil {
				t.Errorf("reserve renewal: %v", err)
			}
			grants <- granted
		})
	}
	workersDone.Wait()
	close(grants)
	count := 0
	for granted := range grants {
		if granted {
			count++
		}
	}
	if count != MaxProofRenewals {
		t.Fatalf("parallel workers received %d renewals, want %d", count, MaxProofRenewals)
	}
	if granted, err := reserveProofRenewal(WithProofRenewalBudget(ctx)); err != nil || !granted {
		t.Fatalf("renewal in a new invocation = %t (%v)", granted, err)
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
	ctx = context.Background()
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
