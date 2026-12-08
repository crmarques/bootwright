package operationstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestTheBlockLimitIsTheLargestPlanTheAreaAdmits(t *testing.T) {
	registration := int64(MaxPlanBytes + MaxOperationBytes + MaxIndexBytes)
	need := func(blocks int) (int, int64) {
		own, owned := 4+3*blocks, registration+int64(blocks)*FirstPassBlockBytes
		removal, removed := 4+3*2*blocks, registration+int64(2*blocks)*FirstPassBlockBytes
		return own + RemovalOperations*removal + ReservedEntries, owned + RemovalOperations*removed + ReservedBytes
	}
	if largest := LargestAdmittedPlan(); reconciliation.MaxBlocks != largest {
		t.Fatalf("the plan's block limit is %d, and the operation area admits the worst case of at most %d blocks", reconciliation.MaxBlocks, largest)
	}
	if entries, bytes := need(reconciliation.MaxBlocks); entries > MaxEntries || bytes > MaxBytes {
		t.Fatalf("an apply of %d Machine blocks needs %d entries and %d bytes, past %d and %d", reconciliation.MaxBlocks, entries, bytes, MaxEntries, MaxBytes)
	}
	if entries, bytes := need(reconciliation.MaxBlocks + 1); entries <= MaxEntries && bytes <= MaxBytes {
		t.Fatalf("an apply of %d Machine blocks needs %d entries and %d bytes, within %d and %d", reconciliation.MaxBlocks+1, entries, bytes, MaxEntries, MaxBytes)
	}
}

func machinePlan(t *testing.T, blocks int) reconciliation.Plan {
	t.Helper()
	definitions := make([]reconciliation.BlockDefinition, 0, blocks)
	for index := range blocks {
		id := fmt.Sprintf("machine-%03d", index)
		definitions = append(definitions, reconciliation.BlockDefinition{
			ID: id, Description: "install " + id, Stage: reconciliation.StageMachines, Kind: "ArtifactServer", Object: id,
			Implementation: "artifact-server-nginx-v1", ContentDigest: strings.Repeat("a", 64), Request: json.RawMessage(`{"name":"` + id + `"}`),
		})
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return plan
}

func TestTheRemovalOfTheLargestAdmittedPlanFitsTheReserve(t *testing.T) {
	ctx := context.Background()
	plan := machinePlan(t, reconciliation.MaxBlocks)
	if RemovalBlocks(plan) != 2*reconciliation.MaxBlocks {
		t.Fatalf("the removal of %d Machine blocks keeps room for %d", reconciliation.MaxBlocks, RemovalBlocks(plan))
	}
	registration := MaxPlanBytes + MaxOperationBytes + MaxIndexBytes
	if entries := AdmissionEntries(plan); entries > MaxEntries || entries != 5+3*len(plan.Blocks)+RoomOf(RemovalBlocks(plan), 0).Entries {
		t.Fatalf("the largest apply and its removal room take %d entries of %d", entries, MaxEntries)
	}
	if bytes := int64(registration) + int64(len(plan.Blocks))*FirstPassBlockBytes + AdmissionBytes(plan, registration); bytes > MaxBytes {
		t.Fatalf("the largest apply at its largest records and its removal room take %d bytes of %d", bytes, MaxBytes)
	}
	store, area := newStore(t)
	operation := testOperation(t, plan)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	for index := range MaxEntries - AdmissionEntries(plan) {
		area.files[fmt.Sprintf("filled/record-%d", index)] = []byte("{}\n")
	}
	if err := store.Claim(ctx, operation.ID, plan); !AtTheBound(err) {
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
