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
	// The encoding fixture predates link validation. Read its bytes through
	// the production decoder, and exercise valid registration separately.
	match := func(golden, status string, operation Operation) {
		t.Helper()
		data := plantOperationRecords(t, area, operation)
		matchesGolden(t, golden, data.registration, true)
		matchesGolden(t, status, data.status, true)
		if stored, err := store.ReadOperation(ctx, operation.ID); err != nil || !reflect.DeepEqual(stored, operation) {
			t.Fatalf("%s read back as %+v (%v)", golden, stored, err)
		}
	}
	match("operation-destroy-staged", "status-destroy-staged", staged)
	seeded := staged
	seeded.ID = "op-" + strings.Repeat("ce", 16)
	seeded.Stage = &Stage{Objects: []string{"Machine/node-01"}, TakenBack: slices.Clone(staged.Stage.TakenBack), KeptPower: slices.Clone(staged.Stage.KeptPower)}
	match("operation-destroy-staged-objects", "status-destroy-staged-objects", seeded)
	restoring := additiveOperation(t, root, applied.ID)
	restoring.ID, restoring.PreviousPublished, restoring.Restores = "op-"+strings.Repeat("ee", 16), staged.ID, staged.ID
	restoring.Bindings = []string{"bind-" + strings.Repeat("33", 16)}
	restoring.Rebound = map[string]string{"bind-" + strings.Repeat("11", 16): restoring.Bindings[0]}
	match("operation-restore", "status-restore", restoring)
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
		{Code: "ceph.unhealthy", Message: "the pool is nearfull", Object: &WarningObject{Kind: "CephPool", Name: "rbd-data"}},
		{Code: "ceph.unready", Message: "a check kept the block from ready"},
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

// Every journal event shape a verb can publish matches its golden: a
// preparation's purpose and machines, a destroy's floor and authorization
// kinds with their targets, a recovered finalization, and a horizon that
// moved past the oldest admissions.
func TestEveryJournalEventShapeMatchesItsGolden(t *testing.T) {
	ctx := context.Background()
	area := emptyArea()
	journal := testJournal(area)
	actor := JournalActor{UID: 1000, Login: "operator"}
	shapes := []struct {
		name      string
		admission JournalAdmission
	}{
		{"journal-prepare", JournalAdmission{Verb: "prepare", Operation: "op-" + strings.Repeat("9a", 16), Actor: actor, Confirmation: "unattended",
			Scope: JournalScope{Machines: []string{"node-01", "node-02"}, Preparation: &reconciliation.PreparationScope{
				Command: "machine prepare", Kind: "install", Targets: []string{"node-01"}, PreparePrerequisites: true}}}},
		{"journal-destroy", JournalAdmission{Verb: "destroy", Actor: actor, Confirmation: "interactive",
			Scope:         JournalScope{Floor: reconciliation.StageMachines, Clusters: []string{"example"}},
			Authorization: []JournalAuthorization{{Kind: reconciliation.AuthorizationDataLoss}, {Kind: "abandon", Target: "node-01"}}}},
		{"journal-finalization", JournalAdmission{Verb: "destroy", Phase: "finalization", Operation: "op-" + strings.Repeat("9b", 16), Actor: actor, Confirmation: "not-required"}},
	}
	for _, shape := range shapes {
		ticket, err := journal.Admit(ctx, shape.admission)
		if err != nil {
			t.Fatalf("%s: %v", shape.name, diagnostics.Of(err))
		}
		matchesGolden(t, shape.name, area.files[journalPath(2*ticket.Sequence()-1)], true)
	}
	for range journalWindow - len(shapes) + 1 {
		if _, err := journal.Admit(ctx, shapes[0].admission); err != nil {
			t.Fatal(err)
		}
	}
	matchesGolden(t, "journal-horizon", area.files[journalHorizonPath], true)
	oldest, receipts, err := NewJournal(area, nil).Receipts(ctx)
	if err != nil || oldest != 2 || len(receipts) != journalWindow || !reflect.DeepEqual(receipts[0].Admission, shapes[1].admission) {
		t.Fatalf("the journal read back from %d as %d receipts (%v)", oldest, len(receipts), err)
	}
}
