package lifecycle

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// killAbandoner is the kill host whose removal of an abandonable block an
// operator may abandon, as the provided-Machine enrollment's is.
type killAbandoner struct{ *killHost }

func (a killAbandoner) AbandonsMachine(block reconciliation.Block) bool {
	return a.abandonable[block.ID]
}

func (killAbandoner) Abandon(_ context.Context, block reconciliation.Block) (Removal, error) {
	return Removal{Description: "leave " + block.Object + " in place", Impacts: []string{"abandon-" + block.Object}, Consumes: []string{reconciliation.AuthorizationDataLoss}}, nil
}

// killFlowJourneys are the journeys whose flows take their own branch through
// the engine: a destroy that keeps going past a removal its host refuses, one
// that abandons a block no observation proves, the continuation of an apply
// an --until paused, and an apply whose host link is lost after the request
// loaded, which records the attempt unknown.
func killFlowJourneys() []killJourney {
	lostLink := func(_ context.Context, _ *testing.T, rig *killRig) {
		rig.host.lost["b"] = 1
	}
	refusing := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.local = true
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err != nil {
			t.Fatalf("the apply a keep-going destroy starts from failed: %v", err)
		}
		rig.host.failures["destroy b"] = 1
	}
	unproved := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.abandonable = map[string]bool{"c": true}
		rig.harness.service.capabilities = killResolverOf(rig.host)
		rig.host.lost["c"], rig.host.silent["c"] = 1, true
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err == nil || !rig.host.partial["c"] {
			t.Fatal("the apply an abandonment starts from did not lose c part way")
		}
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Destroy); err == nil {
			t.Fatal("a destroy over the unproved c completed without abandoning it")
		}
	}
	paused := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.definitions = []reconciliation.BlockDefinition{
			stagedDefinition("a", reconciliation.StageInfrastructureServices),
			stagedDefinition("b", reconciliation.StageAddOns, "a"),
			stagedDefinition("c", reconciliation.StageAddOns, "a", "b"),
		}
		rig.host.definitions[1].Object, rig.host.definitions[2].Object = "lab.b", "lab.c"
		result, err := rig.harness.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Until: "lab.b"})
		if err != nil || result.Receipt.State != string(reconciliation.OperationPaused) {
			t.Fatalf("the apply a paused continuation starts from = %+v (%v)", result, err)
		}
	}
	return []killJourney{
		{name: "keep-going", bound: killBoundKeepGoing, start: refusing, run: reconciliation.Destroy, retry: reconciliation.Destroy, finish: reconciliation.Destroy, keepGoing: true, fails: true},
		{name: "abandon", bound: killBoundDestroy, start: unproved, run: reconciliation.Destroy, retry: reconciliation.Destroy, relaxations: map[string]string{"c": Abandon}},
		{name: "lost-link", bound: killBoundLostOnce, start: lostLink, run: reconciliation.Apply, retry: reconciliation.Apply, finish: reconciliation.Apply, fails: true},
		{name: "paused-continuation", bound: killBoundContinuation, start: paused, run: reconciliation.Apply, retry: reconciliation.Apply},
	}
}

// historyRefused is a workspace whose history page does not read, as one a
// kill left with a broken link does, and which counts the reads it refused.
type historyRefused struct {
	*testWorkspace
	refused *int
}

func (w historyRefused) ReadHistory(context.Context, string, string, func(ContextIdentity, contexts.SelectionHistory, operationstore.Area) error) error {
	*w.refused++
	return errors.New("the history does not read")
}

// Each check the harness gained fails when its defect is planted: a history
// page that does not read, an effect the live run sent with no attempt
// recorded for it, and a cancellation whose cleanup writes still land.
func TestTheKillHarnessFailsEachPlantedDefect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	journey := killJourneys()[slices.IndexFunc(killJourneys(), func(j killJourney) bool { return j.name == "a" })]

	rig := journey.begin(ctx, t)
	refused := 0
	service := rig.harness.service
	service.workspace = historyRefused{testWorkspace: rig.harness.workspace, refused: &refused}
	if failures := killReadable(ctx, service); refused != 1 || !slices.ContainsFunc(failures, func(f string) bool { return strings.HasPrefix(f, "the history page fails") }) {
		t.Fatalf("an unreadable history reported %q after %d refused reads", failures, refused)
	}

	rig = journey.begin(ctx, t)
	if err := journey.invoke(ctx, rig.harness.service, journey.run); err != nil {
		t.Fatal(err)
	}
	if clean := killUnrecordedEffects(rig.live()); len(clean) != 0 {
		t.Fatalf("a completed apply reports %q", clean)
	}
	rig.host.effects["apply c"]++
	if planted := killUnrecordedEffects(rig.live()); !slices.Equal(planted, []string{"apply of c reached the host 2 times under 1 recorded attempts"}) {
		t.Fatalf("an effect with no attempt reported %q", planted)
	}

	names := &killPoints{counts: map[string]int{}}
	rig = journey.begin(ctx, t)
	rig.arm(names)
	if err := journey.invoke(ctx, rig.harness.service, journey.run); err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(names.keys, func(key string) bool { return strings.Contains(key, "/blocks/b/attempt-000001.json") })
	rig = journey.begin(ctx, t)
	invocation, cancel := context.WithCancel(ctx)
	defer cancel()
	points := &killPoints{counts: map[string]int{}, at: at + 1, mode: killModeCancel, cancel: cancel}
	rig.arm(points)
	err := journey.invoke(invocation, rig.harness.service, journey.run)
	if at < 0 || err == nil || invocation.Err() == nil || !points.fired || len(points.keys) <= at+1 {
		t.Fatalf("a cancellation at %d returned %v, cancelled %v, and wrote %v after it", at, err, invocation.Err(), points.keys[min(at+1, len(points.keys)):])
	}
}
