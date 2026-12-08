package operationstore

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func withinTheArea(t *testing.T, area *memoryArea, after string) {
	t.Helper()
	entries, size, err := area.Usage(context.Background())
	if err != nil || entries > MaxEntries || size > MaxBytes {
		t.Fatalf("after %s the area holds %d entries and %d bytes (%v), past its %d and %d", after, entries, size, err, MaxEntries, MaxBytes)
	}
}

func runPass(t *testing.T, store *Store, area *memoryArea, operation Operation, plan reconciliation.Plan, state reconciliation.BlockState) {
	t.Helper()
	ctx := context.Background()
	outcome, effect := reconciliation.OutcomeChanged, reconciliation.EffectCompleted
	if state == reconciliation.BlockFailed {
		outcome, effect = reconciliation.OutcomeFailed, reconciliation.EffectNoEffect
	}
	for _, block := range plan.Blocks {
		release, err := store.AdmitAttempt(ctx, operation, plan, block.ID, false)
		if err != nil {
			t.Fatalf("the attempt of %s under %s refused: %+v", block.ID, operation.ID, diagnostics.Of(err))
		}
		number, err := store.StartAttempt(ctx, operation.ID, block.ID, testBuild)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.CompleteAttempt(ctx, operation.ID, block.ID, number, outcome, effect, state, json.RawMessage(`{}`)); err != nil {
			t.Fatal(err)
		}
		release()
		withinTheArea(t, area, "the attempt of "+block.ID+" under "+operation.ID)
	}
}

// gatedEntries is what the room keeps for the removal plan freezes from a
// gateless inverse: its first pass, one entry more, and its possible gates.
func gatedEntries(plan reconciliation.Plan) int {
	return 5 + 3*RemovalBlocks(plan) + 1
}

func removalOver(t *testing.T, plan reconciliation.Plan, id, source string) (Operation, reconciliation.Plan) {
	t.Helper()
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	removal := testOperation(t, inverse)
	removal.ID, removal.Source = id, source
	return removal, inverse
}

// An apply's retries run until the next one would take the removal room,
// counting every write a retry makes, and refuse there before their effect.
// What they leave holds the removal of the apply, which fails, and one
// removal that replaces it, each through its whole first pass, without the
// area ever passing its bound.
func TestApplyRetriesLeaveTheRoomOfARemovalAndOneThatReplacesIt(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	plan := testPlan(t, "alpha", "beta", "gamma")
	operation := testOperation(t, plan)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	if err := registerFixture(store, ctx, operation, plan); err != nil {
		t.Fatal(err)
	}
	held, _, err := store.held(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	removal, inverse := removalOver(t, plan, "op-"+strings.Repeat("01", 16), operation.ID)
	for index := range MaxEntries - held - RemovalOperations*AdmissionEntries(inverse) - 40 {
		area.files[fmt.Sprintf("filled/record-%d", index)] = []byte("{}\n")
	}
	refused := false
	for range 64 {
		release, err := store.AdmitAttempt(ctx, operation, plan, "alpha", false)
		if err != nil {
			if !IntoTheReserve(err) {
				t.Fatalf("a retry refused outside the reserve: %+v", diagnostics.Of(err))
			}
			refused = true
			break
		}
		number, err := store.StartAttempt(ctx, operation.ID, "alpha", testBuild)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.CompleteAttempt(ctx, operation.ID, "alpha", number, reconciliation.OutcomeFailed, reconciliation.EffectNoEffect, reconciliation.BlockFailed, json.RawMessage(`{}`)); err != nil {
			t.Fatal(err)
		}
		release()
		withinTheArea(t, area, "a retry")
	}
	if !refused {
		t.Fatal("the retries never reached the removal room")
	}
	if err := registerFixture(store, ctx, removal, inverse); err != nil {
		t.Fatalf("the removal did not register beside what the retries left: %+v", diagnostics.Of(err))
	}
	withinTheArea(t, area, "the removal's registration")
	runPass(t, store, area, removal, inverse, reconciliation.BlockFailed)
	replacing := removal
	replacing.ID, replacing.Replaces = "op-"+strings.Repeat("02", 16), removal.ID
	if err := registerFixture(store, ctx, replacing, inverse); err != nil {
		t.Fatalf("the removal that replaces it did not register: %+v", diagnostics.Of(err))
	}
	withinTheArea(t, area, "the replacing removal's registration")
	runPass(t, store, area, replacing, inverse, reconciliation.BlockDone)
}

// A removal's resolution, before it registers, of a block an earlier apply of
// the lineage left unknown keeps the first pass of the removal of the whole
// lineage the index names, not of the earlier apply it writes under. At the
// line it is admitted, one entry past it refuses before its effect, and the
// removal of the whole lineage then registers.
func TestAResolutionUnderAPredecessorKeepsTheLineageRemovalRoom(t *testing.T) {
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
	block := root.Blocks[0].ID
	number, err := store.StartAttempt(ctx, applied.ID, block, testBuild)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteAttempt(ctx, applied.ID, block, number, reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, reconciliation.BlockUnknown, nil); err != nil {
		t.Fatal(err)
	}
	added := additivePlan(t)
	operation := additiveOperation(t, added, applied.ID)
	if err := registerFixture(store, ctx, operation, added); err != nil {
		t.Fatal(err)
	}
	whole, err := reconciliation.Lineage(root, added)
	if err != nil {
		t.Fatal(err)
	}
	removalPlan, err := whole.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	held, _, err := store.held(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for index := range MaxEntries - held - gatedEntries(removalPlan) - (AttemptEntries + 1) - 1 {
		area.files[fmt.Sprintf("filled/record-%d", index)] = []byte("{}\n")
	}
	release, err := store.AdmitAttempt(ctx, applied, root, block, true)
	if err != nil {
		t.Fatalf("the resolution at the line refused: %+v", diagnostics.Of(err))
	}
	release()
	area.files["filled/last"] = []byte("{}\n")
	_, err = store.AdmitAttempt(ctx, applied, root, block, true)
	if refused := diagnostics.Of(err); !IntoTheReserve(err) || len(refused) != 1 ||
		!strings.Contains(refused[0].Message, fmt.Sprintf("beside the %d its registration keeps", gatedEntries(removalPlan))) {
		t.Fatalf("a resolution one entry into the lineage removal's room reported %+v (%v)", refused, err)
	}
	delete(area.files, "filled/last")
	removal := testOperation(t, removalPlan)
	removal.ID, removal.Source = "op-"+strings.Repeat("01", 16), operation.ID
	if err := registerFixture(store, ctx, removal, removalPlan); err != nil {
		t.Fatalf("the removal of the whole lineage did not register: %+v", diagnostics.Of(err))
	}
}

// A fresh apply of MaxBlocks on a context that holds little but its filler is
// refused at its claim one entry short of its own first pass, the first
// passes of its removal and of one removal that replaces it, and
// ReservedEntries, and creates nothing. Admitted at that line it settles
// every block, and its removal and the removal that replaces it register and
// run their first passes within the bound.
func TestAnApplyOfMaxBlocksIsAdmittedOnlyWithItsRemovalRoom(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	ids := make([]string, 0, reconciliation.MaxBlocks)
	for index := range reconciliation.MaxBlocks {
		ids = append(ids, fmt.Sprintf("block-%03d", index))
	}
	plan := testPlan(t, ids...)
	if want := FirstPassEntries(plan) + 2*FirstPassEntries(plan) + ReservedEntries; AdmissionEntries(plan) != want {
		t.Fatalf("an apply of %d blocks is admitted with %d entries free, want %d", len(plan.Blocks), AdmissionEntries(plan), want)
	}
	operation := testOperation(t, plan)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	for index := range MaxEntries - AdmissionEntries(plan) {
		area.files[fmt.Sprintf("filled/record-%d", index)] = []byte("{}\n")
	}
	if err := store.Claim(ctx, operation.ID, plan); !AtTheBound(err) || area.directories[operation.ID] {
		t.Fatalf("a claim one entry short of the removal room = %v", err)
	}
	delete(area.files, "filled/record-0")
	if err := store.Claim(ctx, operation.ID, plan); err != nil {
		t.Fatalf("the claim at the line refused: %+v", diagnostics.Of(err))
	}
	if err := registerFixture(store, ctx, operation, plan); err != nil {
		t.Fatalf("the apply at the line did not register: %+v", diagnostics.Of(err))
	}
	runPass(t, store, area, operation, plan, reconciliation.BlockDone)
	removal, inverse := removalOver(t, plan, "op-"+strings.Repeat("01", 16), operation.ID)
	if err := registerFixture(store, ctx, removal, inverse); err != nil {
		t.Fatalf("the removal did not register: %+v", diagnostics.Of(err))
	}
	runPass(t, store, area, removal, inverse, reconciliation.BlockFailed)
	replacing := removal
	replacing.ID, replacing.Replaces = "op-"+strings.Repeat("02", 16), removal.ID
	if err := registerFixture(store, ctx, replacing, inverse); err != nil {
		t.Fatalf("the removal that replaces it did not register: %+v", diagnostics.Of(err))
	}
	runPass(t, store, area, replacing, inverse, reconciliation.BlockDone)
}

// A chain of staged destroys at every floor, each replacing the one before,
// then a whole destroy that widens the last and fails, and the removal that
// replaces it, all register and run their first passes beside an apply that
// was admitted at the entry line.
func TestAChainOfStagedDestroysAndAFailedWideningRegisterAtTheDirectoryBound(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	stages := append([]reconciliation.Stage{reconciliation.StageInfrastructureServices}, reconciliation.Floors()...)
	definitions := make([]reconciliation.BlockDefinition, 0, len(stages))
	for _, stage := range stages {
		id := "step-" + string(stage)
		definitions = append(definitions, reconciliation.BlockDefinition{
			ID: id, Description: "serve " + id, Stage: stage, Kind: "ArtifactServer", Object: id,
			Implementation: "artifact-server-nginx-v1", ContentDigest: strings.Repeat("a", 64),
			Request: json.RawMessage(`{"name":"` + id + `"}`),
		})
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(err)
	}
	operation := testOperation(t, plan)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	slots := MaxOperations - AdmissionOperations(plan) - 1
	for index := range MaxEntries - AdmissionEntries(plan) - 1 - slots {
		area.files[fmt.Sprintf("filled/record-%d", index)] = []byte("{}\n")
	}
	for index := range slots {
		area.directories["slot-"+FormatIndex(index)] = true
	}
	if err := store.Claim(ctx, operation.ID, plan); err != nil {
		t.Fatalf("the apply at the directory line did not claim: %+v", diagnostics.Of(err))
	}
	if err := registerFixture(store, ctx, operation, plan); err != nil {
		t.Fatalf("the apply at the line did not register: %+v", diagnostics.Of(err))
	}
	runPass(t, store, area, operation, plan, reconciliation.BlockDone)
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	var taken []string
	previous := ""
	floors := reconciliation.Floors()
	for index := range floors {
		floor := floors[len(floors)-1-index]
		id := "step-" + string(floor)
		taken = append([]string{id}, taken...)
		staged, err := inverse.Retain([]string{id})
		if err != nil {
			t.Fatal(err)
		}
		removal := testOperation(t, staged)
		removal.ID, removal.Source, removal.Replaces = fmt.Sprintf("op-%032x", index+1), operation.ID, previous
		removal.Stage = &Stage{Floor: floor, TakenBack: slices.Sorted(slices.Values(taken))}
		if err := registerFixture(store, ctx, removal, staged); err != nil {
			t.Fatalf("the staged destroy at %s did not register: %+v", floor, diagnostics.Of(err))
		}
		runPass(t, store, area, removal, staged, reconciliation.BlockDone)
		previous = removal.ID
	}
	widened, err := inverse.Retain([]string{"step-" + string(reconciliation.StageInfrastructureServices)})
	if err != nil {
		t.Fatal(err)
	}
	for index, state := range []reconciliation.BlockState{reconciliation.BlockFailed, reconciliation.BlockDone} {
		removal := testOperation(t, widened)
		removal.ID, removal.Source, removal.Replaces = fmt.Sprintf("op-%032x", len(floors)+index+1), operation.ID, previous
		if err := registerFixture(store, ctx, removal, widened); err != nil {
			t.Fatalf("the widening destroy %d did not register: %+v", index, diagnostics.Of(err))
		}
		runPass(t, store, area, removal, widened, state)
		previous = removal.ID
	}
	beyond := testOperation(t, widened)
	beyond.ID, beyond.Source, beyond.Replaces = fmt.Sprintf("op-%032x", len(floors)+3), operation.ID, previous
	if err := registerFixture(store, ctx, beyond, widened); !AtTheBound(err) {
		t.Fatalf("a second replacement beyond the directory room registered: %v", err)
	}
}

// While the index names a removal of a lineage, a resolution under an earlier
// apply of it keeps the room of the whole lineage's removal, read from the
// apply that removal takes back: it is refused before its effect, or the
// replacing removal of the whole lineage still registers after it.
func TestAResolutionUnderAPredecessorKeepsTheRoomWhileTheIndexNamesARemoval(t *testing.T) {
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
	block := root.Blocks[0].ID
	number, err := store.StartAttempt(ctx, applied.ID, block, testBuild)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteAttempt(ctx, applied.ID, block, number, reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, reconciliation.BlockUnknown, nil); err != nil {
		t.Fatal(err)
	}
	added := additivePlan(t)
	operation := additiveOperation(t, added, applied.ID)
	if err := registerFixture(store, ctx, operation, added); err != nil {
		t.Fatal(err)
	}
	whole, err := reconciliation.Lineage(root, added)
	if err != nil {
		t.Fatal(err)
	}
	removalPlan, err := whole.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	rootRemoval, err := root.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	first := testOperation(t, removalPlan)
	first.ID, first.Source = "op-"+strings.Repeat("01", 16), operation.ID
	if err := registerFixture(store, ctx, first, removalPlan); err != nil {
		t.Fatal(err)
	}
	held, _, err := store.held(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for index := range MaxEntries - held - AdmissionEntries(rootRemoval) - (AttemptEntries + 1) - 1 {
		area.files[fmt.Sprintf("filled/record-%d", index)] = []byte("{}\n")
	}
	release, err := store.AdmitAttempt(ctx, applied, root, block, true)
	if err != nil {
		if !IntoTheReserve(err) {
			t.Fatalf("the resolution refused with %v", err)
		}
		return
	}
	release()
	for index := range AttemptEntries + 1 {
		area.files[fmt.Sprintf("filled/resolution-%d", index)] = []byte("{}\n")
	}
	replacing := testOperation(t, removalPlan)
	replacing.ID, replacing.Source, replacing.Replaces = "op-"+strings.Repeat("02", 16), operation.ID, first.ID
	if err := registerFixture(store, ctx, replacing, removalPlan); err != nil {
		t.Fatalf("the resolution was admitted, after which the replacing removal of the whole lineage cannot register: %+v", diagnostics.Of(err))
	}
}
