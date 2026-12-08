package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func objectDestroy(h *harness, objects ...string) (*OperationResult, error) {
	return h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Command: Command{Objects: objects}, SkipConfirmation: true})
}

func objectPreview(h *harness, objects ...string) (*PlanResult, error) {
	return h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{Objects: objects}})
}

// An object seed takes back the steps of the named object and what depends on
// them, keeps everything else, and freezes the objects in place of a floor;
// the preview, status and every remedy name it with --object.
func TestAnObjectSeedTakesBackItsStepsAndWhatDependsOnThem(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := twoClusters(t)
	completeApply(t, h)
	preview, err := objectPreview(h, "OpenShiftCluster/a")
	if err != nil || preview.Scope == nil || preview.Scope.Floor != "" || !slices.Equal(preview.Scope.Objects, []string{"OpenShiftCluster/a"}) ||
		!slices.Equal(preview.Scope.Kept, []string{"alpha", "cluster-b"}) {
		t.Fatalf("the object preview reads %+v (%v)", preview, err)
	}
	if _, err := objectDestroy(h, "OpenShiftCluster/a"); err != nil {
		t.Fatalf("destroy --object OpenShiftCluster/a: %+v", diagnostics.Of(err))
	}
	removal, plan := currentRecord(t, h)
	if !trimmed(removal) || removal.Stage.Floor != "" || !slices.Equal(removal.Stage.Objects, []string{"OpenShiftCluster/a"}) ||
		!slices.Equal(removal.Stage.TakenBack, []string{"cluster-a", "gitops-a"}) || !slices.Equal(planIDs(plan), []string{"gitops-a", "cluster-a"}) {
		t.Fatalf("the object destroy recorded %+v over %v", removal, planIDs(plan))
	}
	status, err := h.service.Status(ctx, StatusRequest{ContextName: testContextName})
	if err != nil || status.Lifecycle == nil || !slices.Equal(status.Lifecycle.Objects, []string{"OpenShiftCluster/a"}) || status.Lifecycle.Floor != "" {
		t.Fatalf("status reads %+v (%v)", status, err)
	}
	if flags := frozenFloor(removal).flags(); !slices.Equal(flags, []string{"--object", "OpenShiftCluster/a"}) {
		t.Fatalf("the frozen seed repeats as %v", flags)
	}
}

// The infrastructure-services stage, which no floor reaches, is reached by an
// object seed: a service seed takes back every consumer built on it.
func TestAServiceSeedTakesBackEveryStepBuiltOnIt(t *testing.T) {
	t.Parallel()
	h := twoClusters(t)
	completeApply(t, h)
	if _, err := objectDestroy(h, "ArtifactServer/alpha"); err != nil {
		t.Fatalf("destroy --object ArtifactServer/alpha: %+v", diagnostics.Of(err))
	}
	removal, _ := currentRecord(t, h)
	if !slices.Equal(removal.Stage.TakenBack, []string{"alpha", "cluster-a", "cluster-b", "gitops-a"}) {
		t.Fatalf("the service seed took back %v", removal.Stage.TakenBack)
	}
}

// An object seed names no floor: beside --from-stage or --clusters, malformed,
// naming no owned step, or naming a controller step it refuses
// engine.input-invalid before anything registers.
func TestAnObjectSeedRefusesWhatNoStagedDestroyTakesBack(t *testing.T) {
	t.Parallel()
	controller := stagedDefinition("prerequisites", reconciliation.StageController)
	controller.Kind, controller.Object = string(api.Environment), "lab"
	h := twoClusters(t, controller)
	completeApply(t, h)
	before := untouchedOf(h)
	for _, test := range []struct {
		command Command
		names   string
	}{
		{Command{Objects: []string{"OpenShiftCluster/a"}, Floor: string(reconciliation.StageClusters)}, "--from-stage"},
		{Command{Objects: []string{"OpenShiftCluster/a"}, FloorClusters: []string{"a"}}, "--clusters"},
		{Command{Objects: []string{"cluster-a"}}, "Kind/name"},
		{Command{Objects: []string{"OpenShiftCluster/zulu"}}, "no step of it this context owns"},
		{Command{Objects: []string{"Environment/lab"}}, "controller stage"},
		{Command{Objects: []string{"OpenShiftCluster/a"}, Relaxations: map[string]string{"m": Abandon}}, "abandon="},
	} {
		_, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: test.command})
		if reported := diagnostics.Of(err); firstCode(err) != engineInputInvalid.Code || !strings.Contains(reported[0].Message, test.names) {
			t.Errorf("%+v returned %v %+v", test.command, err, reported)
		}
	}
	before.require(t, h)
}

// Over an unfinished object-seeded destroy, a seed widens it only when it
// seeds every block the frozen seed seeded: a superset of objects and a floor
// seeding them widen; a disjoint object and an object below a frozen floor
// refuse destroy.stage-changed.
func TestObjectSeedsWidenOnlyToASupersetOfSeededBlocks(t *testing.T) {
	t.Parallel()
	failedObject := func(t *testing.T, objects ...string) *harness {
		t.Helper()
		h := twoClusters(t)
		completeApply(t, h)
		h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
		if _, err := objectDestroy(h, objects...); err == nil {
			t.Fatal("an object destroy whose block failed reported success")
		}
		h.capability.outcomes = nil
		return h
	}
	h := failedObject(t, "OpenShiftCluster/a")
	failed, _ := currentRecord(t, h)
	if _, err := objectPreview(h, "OpenShiftCluster/b"); firstCode(err) != destroyStageChanged.Code ||
		!strings.Contains(diagnostics.Of(err)[0].Remediation, "--object OpenShiftCluster/a,OpenShiftCluster/b") {
		t.Fatalf("a disjoint object returned %v", diagnostics.Of(err))
	}
	preview, err := objectPreview(h, "OpenShiftCluster/a", "OpenShiftCluster/b")
	if err != nil || preview.Widens == nil || preview.Widens.Operation != failed.ID || !slices.Equal(preview.Widens.FromObjects, []string{"OpenShiftCluster/a"}) {
		t.Fatalf("the superset preview reads %+v (%v)", preview, err)
	}
	if _, err := objectDestroy(h, "OpenShiftCluster/a", "OpenShiftCluster/b"); err != nil {
		t.Fatalf("the widening: %+v", diagnostics.Of(err))
	}
	widened, _ := currentRecord(t, h)
	if widened.Replaces != failed.ID || !slices.Equal(widened.Stage.Objects, []string{"OpenShiftCluster/a", "OpenShiftCluster/b"}) ||
		!slices.Equal(widened.Stage.TakenBack, []string{"cluster-a", "cluster-b", "gitops-a"}) {
		t.Fatalf("the widening recorded %+v", widened)
	}
	h = failedObject(t, "OpenShiftCluster/a")
	if _, err := clusterDestroy(h, reconciliation.StageClusters, "a"); err != nil {
		t.Fatalf("a floor seeding the frozen objects: %+v", diagnostics.Of(err))
	}
	if covered, _ := currentRecord(t, h); covered.Stage.Floor != reconciliation.StageClusters || len(covered.Stage.Objects) != 0 {
		t.Fatalf("the covering floor recorded %+v", covered.Stage)
	}
	h = twoClusters(t)
	completeApply(t, h)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if _, err := clusterDestroy(h, reconciliation.StageClusters, "a"); err == nil {
		t.Fatal("a narrowed destroy whose block failed reported success")
	}
	h.capability.outcomes = nil
	if _, err := objectPreview(h, "OpenShiftCluster/a"); firstCode(err) != destroyStageChanged.Code {
		t.Fatalf("an object below a frozen floor returned %v", diagnostics.Of(err))
	}
}

// A covering rule is evaluated over the plan: a floor covers objects only when
// it seeds each of their blocks, and objects cover only a subset of objects.
func TestAnObjectSeedCoversByTheBlocksItSeeds(t *testing.T) {
	t.Parallel()
	plan := reconciliation.Plan{Blocks: []reconciliation.Block{
		{BlockDefinition: ownedClusterBlock("cluster-a", api.OpenShiftCluster, "a")},
		{BlockDefinition: stagedDefinition("alpha", reconciliation.StageInfrastructureServices)},
	}}
	step := func(reconciliation.Block) bool { return false }
	objects := func(names ...string) stagedFloor { return stagedFloor{objects: names} }
	for _, test := range []struct {
		wider, held stagedFloor
		covers      bool
	}{
		{objects("ArtifactServer/alpha", "OpenShiftCluster/a"), objects("OpenShiftCluster/a"), true},
		{objects("OpenShiftCluster/a"), objects("ArtifactServer/alpha", "OpenShiftCluster/a"), false},
		{objects("ArtifactServer/alpha"), objects("OpenShiftCluster/a"), false},
		{stagedFloor{stage: reconciliation.StageClusters}, objects("OpenShiftCluster/a"), true},
		{stagedFloor{stage: reconciliation.StageClusters, clusters: []string{"b"}}, objects("OpenShiftCluster/a"), false},
		{stagedFloor{stage: reconciliation.StageSubstrates}, objects("ArtifactServer/alpha"), false},
		{objects("OpenShiftCluster/a"), stagedFloor{stage: reconciliation.StageClusters}, false},
	} {
		if got := test.wider.covers(test.held, plan, step); got != test.covers {
			t.Errorf("%+v covers %+v = %v", test.wider, test.held, got)
		}
	}
}

// Two object-seeded destroys trim the context cumulatively, and the restore
// re-creates exactly their union.
func TestARestoreAfterObjectSeedsRecreatesTheCumulativeSet(t *testing.T) {
	t.Parallel()
	h := twoClusters(t)
	completeApply(t, h)
	for _, object := range []string{"ArtifactServer/a.gitops-a", "OpenShiftCluster/b"} {
		if _, err := objectDestroy(h, object); err != nil {
			t.Fatalf("destroy --object %s: %+v", object, diagnostics.Of(err))
		}
	}
	trimmedTo, _ := currentRecord(t, h)
	if !slices.Equal(trimmedTo.Stage.TakenBack, []string{"cluster-b", "gitops-a"}) {
		t.Fatalf("the second object destroy froze %v", trimmedTo.Stage.TakenBack)
	}
	h.capability.applies = nil
	restoreWith(t, h)
	if restored := slices.Sorted(slices.Values(h.capability.applies)); !slices.Equal(restored, []string{"cluster-b", "gitops-a"}) {
		t.Fatalf("the restore re-created %v", restored)
	}
}

// A destroy without a seed over an unfinished object-seeded destroy continues
// it with its frozen objects.
func TestAnInterruptedObjectSeedContinuesWithItsSeed(t *testing.T) {
	t.Parallel()
	h := twoClusters(t)
	completeApply(t, h)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if _, err := objectDestroy(h, "OpenShiftCluster/a"); err == nil {
		t.Fatal("an object destroy whose block failed reported success")
	}
	h.capability.outcomes = nil
	preview, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy})
	if err != nil || preview.Scope == nil || !slices.Equal(preview.Scope.Objects, []string{"OpenShiftCluster/a"}) {
		t.Fatalf("the continuation preview reads %+v (%v)", preview, err)
	}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("the continuation: %+v", diagnostics.Of(err))
	}
	continued, _ := currentRecord(t, h)
	if !trimmed(continued) || !slices.Equal(continued.Stage.Objects, []string{"OpenShiftCluster/a"}) || !slices.Equal(continued.Stage.TakenBack, []string{"cluster-a", "gitops-a"}) {
		t.Fatalf("the continuation recorded %+v", continued)
	}
}

// Within one impact an object seed ranks before a floor, whatever their sizes.
func TestTheExitSearchOffersObjectSeedsFirstWithinOneImpact(t *testing.T) {
	t.Parallel()
	exits := []takeBackExit{
		{seed: stagedFloor{stage: reconciliation.StageAddOns}, scope: []string{"a"}},
		{seed: stagedFloor{objects: []string{"Machine/m"}}, scope: []string{"a", "b"}, impact: impactRelease},
		{seed: stagedFloor{objects: []string{"OpenShiftCluster/c"}}, scope: []string{"a", "b"}},
		{seed: stagedFloor{stage: reconciliation.StageMachines}, scope: []string{"a"}, impact: impactRelease},
	}
	slices.SortStableFunc(exits, exitOrder)
	var got []string
	for _, exit := range exits {
		got = append(got, exit.seed.named()+" "+exit.impact.String())
	}
	want := []string{"the object OpenShiftCluster/c none", "the add-ons stage none", "the object Machine/m release", "the machines stage release"}
	if !slices.Equal(got, want) {
		t.Fatalf("the exits rank %v, want %v", got, want)
	}
}

// The smallest take-back covering named blocks is the least harmful admitted
// seed whose scope holds them all, an object seed first.
func TestTheSmallestTakeBackCoversItsTargets(t *testing.T) {
	t.Parallel()
	h := twoClusters(t)
	completeApply(t, h)
	operation, plan := currentRecord(t, h)
	states := reconciliation.BlockStates{}
	for _, block := range plan.Blocks {
		states[block.ID] = reconciliation.BlockDone
	}
	service := h.service.serving(command{})
	live, err := service.decider(nil).liveOf(context.Background(), h.service.store(h.workspace.view()), testContextName, operation, plan, states, nil)
	if err != nil {
		t.Fatal(err)
	}
	found, ok := service.smallestTakeBack(context.Background(), testContextName, live, []string{"gitops-a"})
	if !ok || !slices.Equal(found.seed.objects, []string{"ArtifactServer/a.gitops-a"}) || !slices.Equal(found.scope, []string{"gitops-a"}) {
		t.Fatalf("the smallest take-back is %+v (%v)", found, ok)
	}
}
