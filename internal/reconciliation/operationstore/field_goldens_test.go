package operationstore

import (
	"context"
	"encoding/json"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// The optional members of an operation that no apply or plain removal sets: a
// staged removal that replaces an unfinished one and records its rebinds, and
// the restoring apply that takes the staged removal back. Each reads back
// exactly through the reader the engine uses.
func TestOperationRecordsOfTheOptionalMembersMatchTheirGoldens(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	root := goldenPlan(t)
	applied := testOperation(t, root)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	if err := registerFixture(store, ctx, applied, root); err != nil {
		t.Fatal(err)
	}
	inverse, err := root.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	staged := testOperation(t, inverse)
	staged.ID, staged.Source = "op-"+strings.Repeat("cd", 16), applied.ID
	staged.PreviousPublished = applied.ID
	staged.Replaces = "op-" + strings.Repeat("9a", 16)
	staged.Bindings = []string{"bind-" + strings.Repeat("11", 16), "bind-" + strings.Repeat("22", 16)}
	staged.Rebound = map[string]string{"bind-" + strings.Repeat("00", 16): staged.Bindings[1]}
	taken := make([]string, 0, len(inverse.Blocks))
	for _, block := range inverse.Blocks {
		taken = append(taken, block.ID)
	}
	staged.Stage = &Stage{
		Floor: reconciliation.StageClusters, Clusters: []string{"example"}, TakenBack: slices.Sorted(slices.Values(taken)),
		KeptPower: []KeptPower{{Block: slices.Sorted(slices.Values(taken))[0], Machine: "node-01", Power: PoweredOff}},
	}
	if err := registerFixture(store, ctx, staged, inverse); err != nil {
		t.Fatalf("registering the staged removal: %v", diagnostics.Of(err))
	}
	matchesGolden(t, "operation-destroy-staged", area.files[path.Join(staged.ID, "operation.json")], true)
	fresh := New(area, area.logs, fixedClock())
	if stored, err := fresh.ReadOperation(ctx, staged.ID); err != nil || !reflect.DeepEqual(stored, staged) {
		t.Fatalf("the staged removal read back as %+v (%v)", stored, err)
	}
	restoring := additiveOperation(t, root, applied.ID)
	restoring.ID, restoring.PreviousPublished, restoring.Restores = "op-"+strings.Repeat("ee", 16), staged.ID, staged.ID
	restoring.Bindings = []string{"bind-" + strings.Repeat("33", 16)}
	restoring.Rebound = map[string]string{"bind-" + strings.Repeat("11", 16): restoring.Bindings[0]}
	staged.State = reconciliation.OperationDone
	if err := store.UpdateOperation(ctx, staged); err != nil {
		t.Fatalf("finishing the staged removal: %v", diagnostics.Of(err))
	}
	if err := registerFixture(store, ctx, restoring, root); err != nil {
		t.Fatalf("registering the restoring apply: %v", diagnostics.Of(err))
	}
	matchesGolden(t, "operation-restore", area.files[path.Join(restoring.ID, "operation.json")], true)
	if stored, err := fresh.ReadOperation(ctx, restoring.ID); err != nil || !reflect.DeepEqual(stored, restoring) {
		t.Fatalf("the restoring apply read back as %+v (%v)", stored, err)
	}
}

// An attempt that kept warnings, a removal's resolution, and an unknown
// resolution whose observation failed each keep the member that sets them.
func TestAttemptRecordsOfTheOptionalMembersMatchTheirGoldens(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	plan := goldenPlan(t)
	operation := testOperation(t, plan)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	if err := registerFixture(store, ctx, operation, plan); err != nil {
		t.Fatal(err)
	}
	attempt := func(name, block string, number, resolution int) Attempt {
		t.Helper()
		target := path.Join(operation.ID, "blocks", block, "attempt-"+pad(number)+".json")
		if resolution != 0 {
			target = path.Join(operation.ID, "blocks", block, "attempt-"+pad(number)+"-resolution-"+pad(resolution)+".json")
		}
		data, found := area.files[target]
		if !found {
			t.Fatalf("%s was never published", target)
		}
		matchesGolden(t, name, data, true)
		var record Attempt
		if err := decode(data, MaxAttemptBytes, &record); err != nil || validateAttempt(record) != nil {
			t.Fatalf("%s read back as %+v (%v)", name, record, err)
		}
		return record
	}
	if _, err := store.StartAttempt(ctx, operation.ID, "server-lab", testBuild); err != nil {
		t.Fatal(err)
	}
	warnings := []Warning{
		{Code: "storage.health", Message: "the pool is nearfull", Object: &WarningObject{Kind: "CephPool", Name: "rbd-data"}},
		{Code: "storage.not-ready", Message: "a check kept the block from ready"},
	}
	if err := store.CompleteAttempt(ctx, operation.ID, "server-lab", 1, reconciliation.OutcomeChanged, reconciliation.EffectCompleted,
		reconciliation.BlockDone, json.RawMessage(`{"postcondition":true}`), warnings...); err != nil {
		t.Fatalf("completing: %v", diagnostics.Of(err))
	}
	if got := attempt("attempt-warnings", "server-lab", 1, 0); !reflect.DeepEqual(got.Warnings, warnings) {
		t.Fatalf("the attempt kept warnings %+v", got.Warnings)
	}
	installed := testBuild
	installed.ContentDigest = strings.Repeat("b", 64)
	if _, err := store.StartAttempt(ctx, operation.ID, "install-node-01", installed); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteAttempt(ctx, operation.ID, "install-node-01", 1, reconciliation.OutcomeUnknown, reconciliation.EffectUnknown,
		reconciliation.BlockUnknown, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartResolution(ctx, operation.ID, "install-node-01", 1, installed, true); err != nil {
		t.Fatal(err)
	}
	failure := &ObservationFailure{Code: "lifecycle.state", Message: "the adapter could not reach node-01", Remediation: "restore its access, then repeat the destroy"}
	if err := store.CompleteResolution(ctx, operation.ID, "install-node-01", 1, 1, reconciliation.OutcomeUnknown, reconciliation.EffectUnknown,
		reconciliation.BlockUnknown, nil, failure); err != nil {
		t.Fatalf("completing the resolution: %v", diagnostics.Of(err))
	}
	if got := attempt("resolution-unknown-failure", "install-node-01", 1, 1); !got.Removal || got.Failure == nil || *got.Failure != *failure {
		t.Fatalf("the unknown resolution kept %+v", got)
	}
}

func pad(number int) string {
	name, _ := reconciliation.FormatNumber(number)
	return name
}

// A receipt keeps the machines and the continued operations its apply was
// scoped to, and a preparation's receipt keeps its purpose.
func TestAnApplyReceiptOfEveryScopeMatchesItsGolden(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	plan := goldenPlan(t)
	operation := testOperation(t, plan)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	scope := &reconciliation.PreparationScope{Command: "machine prepare", Kind: "install", Targets: []string{"node-01"}, PreparePrerequisites: true}
	scoped := ApplyInvocation{
		Revision: operation.Revision, EntryPoint: "apply", Machines: []string{"node-01", "node-02"},
		Continued: []string{"op-" + strings.Repeat("9a", 16)},
	}
	if _, err := store.AdmitApplyInvocation(ctx, scoped, operation, plan, true); err != nil {
		t.Fatalf("admitting the scoped apply: %v", diagnostics.Of(err))
	}
	if err := store.FinishApplyInvocation(ctx, 1, InvocationSucceeded); err != nil {
		t.Fatal(err)
	}
	prepared := ApplyInvocation{Revision: operation.Revision, EntryPoint: "prepare", Preparation: scope}
	if _, err := store.AdmitApplyInvocation(ctx, prepared, operation, plan, true); err != nil {
		t.Fatalf("admitting the preparation: %v", diagnostics.Of(err))
	}
	matchesGolden(t, "apply-invocations-scoped", area.files[ApplyInvocationRecordPath], true)
	receipts, err := New(area, area.logs, fixedClock()).ApplyInvocations(ctx)
	if err != nil || len(receipts) != 2 || len(receipts[0].Machines) != 2 || len(receipts[0].Continued) != 1 || !reflect.DeepEqual(receipts[1].Preparation, scope) {
		t.Fatalf("the receipts read back as %+v (%v)", receipts, err)
	}
}
