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
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore/areadouble"
)

// additivePlan is an apply that adds one block to the lineage goldenPlan makes,
// waiting for that lineage's server block as a prerequisite.
func additivePlan(t *testing.T) reconciliation.Plan {
	t.Helper()
	fresh, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{
		{
			ID: "gateway-lab", Description: "serve a gateway for lab", Stage: reconciliation.StageInfrastructureServices,
			Dependencies: []string{"server-lab"}, Impacts: []string{"create-container-unit gateway"},
			Kind: "ArtifactServer", Object: "gateway", Implementation: "artifact-server-nginx-v1",
			ContentDigest: strings.Repeat("a", 64), Request: json.RawMessage(`{"name":"gateway"}`),
		},
		goldenPlanBlock(t, "server-lab"), goldenPlanBlock(t, "install-node-01"),
	})
	if err != nil {
		t.Fatal(err)
	}
	added, err := reconciliation.Additive(fresh, goldenPlan(t))
	if err != nil {
		t.Fatalf("adding: %v", diagnostics.Of(err))
	}
	return added
}

func goldenPlanBlock(t *testing.T, id string) reconciliation.BlockDefinition {
	t.Helper()
	block, found := goldenPlan(t).Block(id)
	if !found {
		t.Fatalf("the golden plan holds no %s", id)
	}
	return block.BlockDefinition
}

func additiveOperation(t *testing.T, plan reconciliation.Plan, predecessor string) Operation {
	t.Helper()
	operation := testOperation(t, plan)
	operation.ID, operation.Predecessor = "op-"+strings.Repeat("ef", 16), predecessor
	return operation
}

// An additive apply names the apply it adds to and freezes its edges into that
// apply as prerequisites. The pair reads back exactly, and its goldens pin the
// encoding of both new members.
func TestAnAdditiveApplyRecordMatchesItsGolden(t *testing.T) {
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
	added := additivePlan(t)
	operation := additiveOperation(t, added, applied.ID)
	operation.PreviousPublished = applied.ID
	if err := registerFixture(store, ctx, operation, added); err != nil {
		t.Fatalf("registering the addition: %v", diagnostics.Of(err))
	}
	matchesGolden(t, "operation-additive", area.files[path.Join(operation.ID, "operation.json")], true)
	matchesGolden(t, "status-additive", area.files[path.Join(operation.ID, "status.json")], true)
	matchesGolden(t, "plan-additive", area.files[path.Join(operation.ID, "plan.json")], true)
	fresh := New(area, area.logs, fixedClock())
	if stored, err := fresh.ReadOperation(ctx, operation.ID); err != nil || !reflect.DeepEqual(stored, operation) {
		t.Fatalf("the addition read back as %+v (%v)", stored, err)
	}
	plan, err := fresh.ReadPlan(ctx, operation.ID)
	if err != nil || !reflect.DeepEqual(plan, added) {
		t.Fatalf("the addition's plan read back as %+v (%v)", plan, err)
	}
	block, _ := plan.Block("gateway-lab")
	if !slices.Equal(block.Prerequisites, []string{"server-lab"}) || len(block.Dependencies) != 0 {
		t.Fatalf("gateway-lab carries prerequisites %v and dependencies %v", block.Prerequisites, block.Dependencies)
	}
	whole, err := reconciliation.Lineage(root, plan)
	if err != nil {
		t.Fatalf("joining: %v", diagnostics.Of(err))
	}
	if got, _ := whole.Block("gateway-lab"); !slices.Equal(got.Dependencies, []string{"server-lab"}) {
		t.Fatalf("the lineage folds gateway-lab to %v", got.Dependencies)
	}
}

// predecessor is an optional member: a record that names none encodes exactly
// as a record written before the member existed, so no version moves.
func TestAnOperationWithoutAPredecessorEncodesNoMember(t *testing.T) {
	plan := testPlan(t, "alpha")
	encoded, err := encode(testOperation(t, plan), MaxOperationBytes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "predecessor") {
		t.Fatalf("operation.json = %s", encoded)
	}
	withPredecessor, err := encode(additiveOperation(t, plan, "op-"+strings.Repeat("11", 16)), MaxOperationBytes)
	if err != nil || !strings.Contains(string(withPredecessor), `"predecessor":"op-`+strings.Repeat("11", 16)+`","bindings":`) {
		t.Fatalf("operation.json = %s (%v)", withPredecessor, err)
	}
	var read Operation
	if err := decode(withPredecessor, MaxOperationBytes, &read); err != nil || validateOperation(read) != nil || read.Predecessor == "" {
		t.Fatalf("the record decoded as %+v (%v)", read, err)
	}
}

func TestAPredecessorIsAnotherApplyOperationsIdentity(t *testing.T) {
	ctx := context.Background()
	plan := testPlan(t, "alpha")
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	other := "op-" + strings.Repeat("11", 16)
	for name, arrange := range map[string]func() (Operation, reconciliation.Plan){
		"itself": func() (Operation, reconciliation.Plan) {
			operation := testOperation(t, plan)
			operation.Predecessor = operation.ID
			return operation, plan
		},
		"a removal": func() (Operation, reconciliation.Plan) {
			operation := testOperation(t, inverse)
			operation.Source, operation.Predecessor = other, "op-"+strings.Repeat("22", 16)
			return operation, inverse
		},
		"a malformed identity": func() (Operation, reconciliation.Plan) {
			operation := testOperation(t, plan)
			operation.Predecessor = "operation-1"
			return operation, plan
		},
		"a run identity": func() (Operation, reconciliation.Plan) {
			operation := testOperation(t, plan)
			operation.Predecessor = "run-" + strings.Repeat("11", 16)
			return operation, plan
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, _ := newStore(t)
			if _, err := store.Index(ctx); err != nil {
				t.Fatal(err)
			}
			operation, frozen := arrange()
			if err := validateOperation(operation); !reflect.DeepEqual(diagnostics.Of(err), diagnostics.Of(recordError("lifecycle operation predecessor is invalid"))) {
				t.Fatalf("an operation with %s validated: %v", name, diagnostics.Of(err))
			}
			err := registerFixture(store, ctx, operation, frozen)
			if !reflect.DeepEqual(diagnostics.Of(err), diagnostics.Of(recordError("lifecycle operation predecessor is invalid"))) {
				t.Fatalf("an operation with %s registered: %v", name, diagnostics.Of(err))
			}
		})
	}
}

func TestPrerequisitesRefuseBesideARecordThatNamesNoPredecessor(t *testing.T) {
	ctx := context.Background()
	added := additivePlan(t)
	want := recordError("the frozen plan holds prerequisites beside an operation that names no predecessor")
	store, _ := newStore(t)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	if err := registerFixture(store, ctx, additiveOperation(t, added, ""), added); !reflect.DeepEqual(diagnostics.Of(err), diagnostics.Of(want)) {
		t.Fatalf("registering prerequisites without a predecessor: %v", diagnostics.Of(err))
	}

	registered, area := newStore(t)
	if _, err := registered.Index(ctx); err != nil {
		t.Fatal(err)
	}
	applied := testOperation(t, goldenPlan(t))
	if err := registerFixture(registered, ctx, applied, goldenPlan(t)); err != nil {
		t.Fatal(err)
	}
	operation := additiveOperation(t, added, applied.ID)
	if err := registerFixture(registered, ctx, operation, added); err != nil {
		t.Fatal(err)
	}
	record, err := registered.ReadOperation(ctx, operation.ID)
	if err != nil {
		t.Fatal(err)
	}
	record.Predecessor = ""
	plantOperationRecords(t, area, record)
	if _, err := New(area, area.logs, fixedClock()).ReadPlan(ctx, operation.ID); !reflect.DeepEqual(diagnostics.Of(err), diagnostics.Of(want)) {
		t.Fatalf("reading prerequisites beside a record without a predecessor: %v", diagnostics.Of(err))
	}
}

// An additive apply's attempts keep free what the one removal of its whole
// lineage needs, so an attempt of a plan that cannot be inverted alone is
// admitted, and the reserve is that of the lineage's inverse.
func TestAnAdditiveApplyKeepsTheReserveOfItsWholeLineagesRemoval(t *testing.T) {
	ctx := context.Background()
	store, _ := newStore(t)
	root := goldenPlan(t)
	applied := testOperation(t, root)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	if err := registerFixture(store, ctx, applied, root); err != nil {
		t.Fatal(err)
	}
	added := additivePlan(t)
	operation := additiveOperation(t, added, applied.ID)
	if err := registerFixture(store, ctx, operation, added); err != nil {
		t.Fatal(err)
	}
	release, err := store.AdmitAttempt(ctx, operation, added, "gateway-lab", false)
	if err != nil {
		t.Fatalf("an attempt of the additive apply refused: %+v", diagnostics.Of(err))
	}
	release()
	whole, err := reconciliation.Lineage(root, added)
	if err != nil {
		t.Fatal(err)
	}
	removal, err := whole.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	pass, err := store.firstRemoval(ctx, operation, added)
	if err != nil || pass.entries != gatedEntries(removal) {
		t.Fatalf("the additive apply keeps %d entries (%v), want its lineage removal's %d", pass.entries, err, gatedEntries(removal))
	}
	kept := pass.bytes
	rootOnly, err := root.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	_, registration, err := store.removalOf(ctx, applied, root)
	if alone := removalPass(len(rootOnly.Blocks), registration).bytes; err != nil || alone >= kept || len(removal.Blocks) <= len(rootOnly.Blocks) {
		t.Fatalf("the lineage keeps %d bytes beside the root's %d (%v)", kept, alone, err)
	}
}

func TestTheReserveOfAnAdditiveApplyRefusesALineageItCannotRead(t *testing.T) {
	ctx := context.Background()
	store, _ := newStore(t)
	added := additivePlan(t)
	operation := additiveOperation(t, added, "op-"+strings.Repeat("77", 16))
	if _, err := store.firstRemoval(ctx, operation, added); err == nil {
		t.Fatal("a reserve was computed over a predecessor that has no record")
	}
}

// An additive apply is admitted only while the area also holds the first pass
// of the one removal that takes its whole lineage back. With room for the
// added plan's own removal but not for the lineage's, a claim and a
// registration both refuse at the bound and create nothing, and one more free
// entry per extra lineage block admits both.
func TestAnAdditiveApplyIsAdmittedAgainstItsLineagesRemoval(t *testing.T) {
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
	added := additivePlan(t)
	operation := additiveOperation(t, added, applied.ID)
	whole, err := reconciliation.Lineage(root, added)
	if err != nil {
		t.Fatal(err)
	}
	removal, err := whole.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	extra := RemovalOperations * (gatedEntries(removal) - gatedEntries(added))
	if extra <= 0 {
		t.Fatalf("the lineage removal holds %d first-pass entries beside the addition's %d", FirstPassEntries(removal), FirstPassEntries(added))
	}
	held, _, err := store.held(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	padding := MaxEntries - held - AdmissionEntries(added) - extra + 1
	for index := range padding {
		area.files["retained/record-"+FormatIndex(index)] = []byte("{}\n")
	}
	if alone := MaxEntries - (held + padding); alone < AdmissionEntries(added) {
		t.Fatalf("the area leaves %d entries, which does not admit the addition alone (%d)", alone, AdmissionEntries(added))
	}
	refused := func(err error) {
		t.Helper()
		reported := diagnostics.Of(err)
		if len(reported) != 1 || reported[0].Code != "operations.retention-full" || !strings.Contains(reported[0].Message, "retained the maximum number of lifecycle operations") ||
			!strings.Contains(reported[0].Message, "this apply needs") || areadouble.IsDirectory(area.files, area.directories, operation.ID) {
			t.Fatalf("admission reported %+v, want the retained-operation refusal naming the bound with nothing created", reported)
		}
	}
	refused(store.ClaimAdding(ctx, operation.ID, added, applied.ID, ""))
	refused(registerFixture(store, ctx, operation, added))
	free := MaxEntries - AdmissionEntries(added) - extra
	now, _, err := store.held(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for index := range now - free {
		delete(area.files, "retained/record-"+FormatIndex(index))
	}
	if err := store.ClaimAdding(ctx, operation.ID, added, applied.ID, ""); err != nil {
		t.Fatalf("the claim refused with the lineage removal's room free: %+v", diagnostics.Of(err))
	}
	if err := registerFixture(store, ctx, operation, added); err != nil {
		t.Fatalf("the registration refused with the lineage removal's room free: %+v", diagnostics.Of(err))
	}
}

// A restoring apply repeats a step its predecessor holds only over the staged
// destroy it names: the claim, the registration and every attempt reserve fold
// that destroy's taken-back set between the two, so the repeat is admitted and
// the lineage's removal holds each step once; without the restore the same
// plan repeats the step and is refused as damaged records.
func TestARestoringApplyIsAdmittedOverTheStagedDestroyItRestores(t *testing.T) {
	ctx := context.Background()
	store, _ := newStore(t)
	root := goldenPlan(t)
	applied := testOperation(t, root)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	if err := registerFixture(store, ctx, applied, root); err != nil {
		t.Fatal(err)
	}
	scoped, err := root.Retain([]string{"install-node-01"})
	if err != nil {
		t.Fatal(err)
	}
	inverse, err := scoped.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	removal := testOperation(t, inverse)
	removal.ID, removal.Source = "op-"+strings.Repeat("cd", 16), applied.ID
	removal.Stage = &Stage{Floor: reconciliation.StageMachines, TakenBack: []string{"install-node-01"}}
	if err := registerFixture(store, ctx, removal, inverse); err != nil {
		t.Fatalf("registering the staged destroy: %v", diagnostics.Of(err))
	}
	removal, err = store.ReadOperation(ctx, removal.ID)
	if err != nil {
		t.Fatal(err)
	}
	removal.State = reconciliation.OperationDone
	if err := store.UpdateOperation(ctx, removal); err != nil {
		t.Fatal(err)
	}
	kept, err := root.Retain([]string{"server-lab"})
	if err != nil {
		t.Fatal(err)
	}
	added, err := reconciliation.Restoring(root, kept)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{goldenPlanBlock(t, "server-lab")})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ClaimAdding(ctx, "op-"+strings.Repeat("9a", 16), repeated, applied.ID, removal.ID); err == nil || !strings.Contains(firstMessage(err), "repeats the block server-lab") {
		t.Fatalf("a restore repeating a step its staged destroy kept was admitted: %v", err)
	}
	operation := additiveOperation(t, added, applied.ID)
	if err := store.ClaimAdding(ctx, operation.ID, added, applied.ID, ""); err == nil || !strings.Contains(firstMessage(err), "repeats the block install-node-01") {
		t.Fatalf("a repeat over no restore was admitted: %v", err)
	}
	if err := store.ClaimAdding(ctx, operation.ID, added, applied.ID, removal.ID); err != nil {
		t.Fatalf("the restore's claim: %v", diagnostics.Of(err))
	}
	operation.Restores = removal.ID
	if err := registerFixture(store, ctx, operation, added); err != nil {
		t.Fatalf("registering the restore: %v", diagnostics.Of(err))
	}
	release, err := store.AdmitAttempt(ctx, operation, added, "install-node-01", false)
	if err != nil {
		t.Fatalf("the restore's attempt: %v", diagnostics.Of(err))
	}
	release()
	unrestored := operation
	unrestored.Restores = removal.ID[:len(removal.ID)-2] + "00"
	if _, err := store.lineageRemoval(ctx, unrestored, added); err == nil {
		t.Fatal("a restore naming no staged destroy of its predecessor was admitted")
	}
}

func firstMessage(err error) string {
	if reported := diagnostics.Of(err); len(reported) != 0 {
		return reported[0].Message
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// A staged destroy freezes every kept host its steps are taken back on as a
// power target that proves it off: a plan keeping a host no target names, a
// target in another state or out of order, and a destroy without a stage
// keeping hosts are each refused as damaged records.
func TestAStagedDestroyProvesEveryKeptHostByAPowerTarget(t *testing.T) {
	ctx := context.Background()
	root := goldenPlan(t)
	applied := testOperation(t, root)
	scoped, err := root.Retain([]string{"install-node-01"})
	if err != nil {
		t.Fatal(err)
	}
	inverse, err := scoped.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	definition := inverse.Blocks[0].BlockDefinition
	definition.Inverse = &reconciliation.Inverse{KeptHosts: []string{"node-01"}}
	kept, err := reconciliation.NewPlan(reconciliation.Destroy, []reconciliation.BlockDefinition{definition})
	if err != nil {
		t.Fatal(err)
	}
	target := func(block, power string) KeptPower {
		return KeptPower{Block: block, Machine: strings.TrimPrefix(block, "machine-"), Power: power}
	}
	for name, test := range map[string]struct {
		stage  *Stage
		admits bool
	}{
		"proved off":           {stage: &Stage{KeptPower: []KeptPower{target("machine-node-01", PoweredOff)}}, admits: true},
		"no target":            {stage: &Stage{}},
		"another host":         {stage: &Stage{KeptPower: []KeptPower{target("machine-node-02", PoweredOff)}}},
		"proved on":            {stage: &Stage{KeptPower: []KeptPower{target("machine-node-01", PoweredOn)}}, admits: true},
		"reachable":            {stage: &Stage{KeptPower: []KeptPower{target("machine-node-01", Reachable)}}, admits: true},
		"another power state":  {stage: &Stage{KeptPower: []KeptPower{target("machine-node-01", "standby")}}},
		"targets out of order": {stage: &Stage{KeptPower: []KeptPower{target("machine-node-02", PoweredOff), target("machine-node-01", PoweredOff)}}},
		"no stage":             {},
	} {
		store, _ := newStore(t)
		if _, err := store.Index(ctx); err != nil {
			t.Fatal(err)
		}
		if err := registerFixture(store, ctx, applied, root); err != nil {
			t.Fatal(err)
		}
		removal := testOperation(t, kept)
		removal.ID, removal.Source = "op-"+strings.Repeat("cd", 16), applied.ID
		if test.stage != nil {
			test.stage.Floor, test.stage.TakenBack = reconciliation.StageMachines, []string{"install-node-01"}
			removal.Stage = test.stage
		}
		if err := registerFixture(store, ctx, removal, kept); (err == nil) != test.admits {
			t.Errorf("registering a staged destroy whose kept host is %s returned %v", name, diagnostics.Of(err))
		}
	}
}

// A staged destroy's clusters are an ordered set of names under the machines,
// clusters or add-ons floor; any other floor, order or name is a damaged record.
func TestAStagedDestroyNamesItsClustersOnlyUnderAClusterFloor(t *testing.T) {
	for name, test := range map[string]struct {
		floor    reconciliation.Stage
		clusters []string
		admits   bool
	}{
		"the clusters floor":   {floor: reconciliation.StageClusters, clusters: []string{"a", "b"}, admits: true},
		"the add-ons floor":    {floor: reconciliation.StageAddOns, clusters: []string{"a"}, admits: true},
		"no clusters":          {floor: reconciliation.StageMachines, admits: true},
		"the machines floor":   {floor: reconciliation.StageMachines, clusters: []string{"a"}, admits: true},
		"the substrates floor": {floor: reconciliation.StageSubstrates, clusters: []string{"a"}},
		"out of order":         {floor: reconciliation.StageClusters, clusters: []string{"b", "a"}},
		"repeated":             {floor: reconciliation.StageClusters, clusters: []string{"a", "a"}},
		"an unsafe name":       {floor: reconciliation.StageClusters, clusters: []string{"a/b"}},
	} {
		err := validateStage(reconciliation.Destroy, &Stage{Floor: test.floor, Clusters: test.clusters, TakenBack: []string{"install-node-01"}})
		if (err == nil) != test.admits {
			t.Errorf("a staged destroy naming clusters at %s returned %v", name, err)
		}
	}
}

// A zero-block apply that names the apply its staged destroy removed and that
// destroy is the settle of a trimmed context: the store claims, registers and
// reads it back with today's members, and its lineage's removal holds only the
// steps the context keeps.
func TestTheStoreAcceptsAZeroBlockApplyWithPredecessorAndRestores(t *testing.T) {
	ctx := context.Background()
	store, _ := newStore(t)
	root := goldenPlan(t)
	applied := testOperation(t, root)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	if err := registerFixture(store, ctx, applied, root); err != nil {
		t.Fatal(err)
	}
	scoped, err := root.Retain([]string{"install-node-01"})
	if err != nil {
		t.Fatal(err)
	}
	inverse, err := scoped.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	removal := testOperation(t, inverse)
	removal.ID, removal.Source = "op-"+strings.Repeat("cd", 16), applied.ID
	removal.Stage = &Stage{Floor: reconciliation.StageMachines, TakenBack: []string{"install-node-01"}}
	if err := registerFixture(store, ctx, removal, inverse); err != nil {
		t.Fatalf("registering the staged destroy: %v", diagnostics.Of(err))
	}
	removal, err = store.ReadOperation(ctx, removal.ID)
	if err != nil {
		t.Fatal(err)
	}
	removal.State = reconciliation.OperationDone
	if err := store.UpdateOperation(ctx, removal); err != nil {
		t.Fatal(err)
	}
	settle, err := reconciliation.RestoringNone(root)
	if err != nil || len(settle.Blocks) != 0 {
		t.Fatalf("the settle's plan is %+v (%v)", settle, err)
	}
	operation := additiveOperation(t, settle, applied.ID)
	operation.Restores = removal.ID
	if err := store.ClaimAdding(ctx, operation.ID, settle, applied.ID, removal.ID); err != nil {
		t.Fatalf("the settle's claim: %v", diagnostics.Of(err))
	}
	if err := registerFixture(store, ctx, operation, settle); err != nil {
		t.Fatalf("registering the settle: %v", diagnostics.Of(err))
	}
	read, err := store.ReadPlan(ctx, operation.ID)
	if err != nil || len(read.Blocks) != 0 || read.Verb != reconciliation.Apply {
		t.Fatalf("the settle's plan reads %+v (%v)", read, err)
	}
	record, err := store.ReadOperation(ctx, operation.ID)
	if err != nil || record.Predecessor != applied.ID || record.Restores != removal.ID {
		t.Fatalf("the settle's record reads %+v (%v)", record, err)
	}
	left, err := store.lineageRemoval(ctx, operation, settle)
	if err != nil {
		t.Fatalf("the settle's lineage removal: %v", diagnostics.Of(err))
	}
	var ids []string
	for _, block := range left.Blocks {
		ids = append(ids, block.ID)
	}
	if !slices.Equal(ids, []string{"server-lab"}) {
		t.Fatalf("the settle's lineage removes %v, want only the kept server-lab", ids)
	}
}
