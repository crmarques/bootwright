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

func (a killAbandoner) Loci(block reconciliation.Block) []Locus {
	return machineLocus(block, a.abandonable[block.ID], Abandon)
}

func (a killAbandoner) AbandonHost(block reconciliation.Block) (string, bool, error) {
	return a.hostedOn[block.ID], a.hostedOn[block.ID] != "", nil
}

func (killAbandoner) Relax(_ context.Context, block reconciliation.Block, _, _ string) (Removal, error) {
	return Removal{Description: "leave " + block.Object + " in place", Impacts: []string{"abandon-" + block.Object},
		Effects: []reconciliation.LocatedEffect{reconciliation.LeftEffect(reconciliation.EffectData, reconciliation.RootOf(block.Object), "the abandoned Machine and its data")}}, nil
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
		rig.harness.reconfigure(func(c *TestConfig) { c.Capabilities = killResolverOf(rig.host) })
		rig.host.lost["c"], rig.host.silent["c"] = 1, true
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err == nil || !rig.host.partial["c"] {
			t.Fatal("the apply an abandonment starts from did not lose c part way")
		}
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Destroy); err == nil {
			t.Fatal("a destroy over the unproved c completed without abandoning it")
		}
	}
	hostLost := func(ctx context.Context, t *testing.T, rig *killRig) {
		t.Helper()
		rig.host.abandonable, rig.host.hostedOn = map[string]bool{"a": true, "b": true}, map[string]string{"b": "a"}
		rig.harness.reconfigure(func(c *TestConfig) { c.Capabilities = killResolverOf(rig.host) })
		if err := killInvoke(ctx, rig.harness.service, reconciliation.Apply); err != nil {
			t.Fatalf("the apply a hosted abandonment starts from failed: %v", err)
		}
		rig.host.silent["a"], rig.host.silent["b"] = true, true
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
		// The lost host also produced access. Its data stays, but withdrawing
		// that access from custody still requires its own consent.
		{name: "hosted-abandon", bound: killBoundDestroy, start: hostLost, run: reconciliation.Destroy, retry: reconciliation.Destroy,
			authorizations: []string{reconciliation.AuthorizationDataLoss}, relaxations: map[string]string{"a": Abandon}, continued: map[string]string{"a": Abandon, "b": Abandon}},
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

func (w historyRefused) ReadHistory(context.Context, string, string, func(ContextIdentity, contexts.SelectionHistory, operationstore.Area, JournalRead) error) error {
	*w.refused++
	return errors.New("the history does not read")
}

// Each check the harness gained fails when its defect is planted: a history
// page that does not read, an effect the live run sent with no attempt
// recorded for it, a cancellation whose cleanup writes still land, and each
// dead end the exit mode refuses.
func TestTheKillHarnessFailsEachPlantedDefect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	journey := killJourneys()[slices.IndexFunc(killJourneys(), func(j killJourney) bool { return j.name == "a" })]

	rig := journey.begin(ctx, t)
	refused := 0
	service := rig.harness.service
	service = service.reconfigured(func(c *TestConfig) {
		c.Workspace = historyRefused{testWorkspace: rig.harness.workspace, refused: &refused}
	})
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
	store := recordsOf(rig.harness)
	index, err := store.Index(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Send the host another call after its attempt has completed.
	if _, err := rig.host.Apply(ctx, Execution{Operation: index.Current, Attempt: 1, Block: reconciliation.Block{BlockDefinition: definition("c")}}); err != nil {
		t.Fatal(err)
	}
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
	err = journey.invoke(invocation, rig.harness.service, journey.run)
	if at < 0 || err == nil || invocation.Err() == nil || !points.fired || len(points.keys) <= at+1 {
		t.Fatalf("a cancellation at %d returned %v, cancelled %v, and wrote %v after it", at, err, invocation.Err(), points.keys[min(at+1, len(points.keys)):])
	}

	plantedExitDeadEnds(t)
}

// plantedExits is a store whose status offers fixed steps over a fixed rest
// and state, and whose steps succeed unless planted to refuse; it records
// every step it was asked to run.
type plantedExits struct {
	offered  []string
	rest     string
	refusals map[string]error
	asked    int
	ran      []string
}

func (p *plantedExits) world() killExits {
	return killExits{
		steps: func() ([]string, error) {
			p.asked++
			return p.offered, nil
		},
		rest:  func() string { return p.rest },
		state: func() killState { return killState{rest: p.rest} },
		invoke: func(step killStep) error {
			p.ran = append(p.ran, step.text)
			return p.refusals[step.text]
		},
		invariants: func() []string { return nil },
	}
}

// Each rule the exit mode follows fails when its defect is planted: exits that
// never settle, a refusal whose remedy names no command the harness runs or
// one that is refused too, and status that offers no step over an operation
// still running short of the end; each control beside it passes.
func plantedExitDeadEnds(t *testing.T) {
	t.Helper()
	journey := killJourney{name: "planted", bound: 1, retry: reconciliation.Apply}
	end := killState{rest: "applied"}
	apply, destroy := "bootwright apply --context lab", "bootwright destroy --context lab"
	abandoning := destroy + " --authorize abandon=c"
	failsWith := func(failures []string, prefix string) bool {
		return len(failures) == 1 && strings.HasPrefix(failures[0], prefix)
	}

	unsettled := &plantedExits{offered: []string{apply}, rest: "incomplete apply failed"}
	failures, _ := killFollowExits(unsettled.world(), journey, end)
	if !failsWith(failures, "3 exits status names leave") || len(unsettled.ran) != journey.bound+2 {
		t.Fatalf("exits that never settle reported %q after running %q", failures, unsettled.ran)
	}

	for name, row := range map[string]struct {
		remedy   string
		refused  []string
		ran      []string
		deadEnds bool
	}{
		"a remedy that names no command":     {remedy: "restore the host of c", ran: []string{destroy}, deadEnds: true},
		"a remedy whose command is refused":  {remedy: "repeat " + abandoning, refused: []string{abandoning}, ran: []string{destroy, abandoning}, deadEnds: true},
		"a remedy whose command is admitted": {remedy: "repeat " + abandoning, ran: []string{destroy, abandoning}},
	} {
		refusals := map[string]error{destroy: testRefusal.Fail("the host of c refused", row.remedy)}
		for _, command := range row.refused {
			refusals[command] = testRefusal.Fail("the host of c refused again", "restore the host of c")
		}
		refusing := &plantedExits{offered: []string{destroy}, rest: "incomplete apply failed", refusals: refusals}
		step, _, _ := killParseStep(destroy)
		failures := killRunStep(refusing.world(), step)
		if failsWith(failures, "the offered \""+destroy+"\" refuses, and no remedy it names is admitted") != row.deadEnds || !slices.Equal(refusing.ran, row.ran) {
			t.Fatalf("%s reported %q after running %q", name, failures, refusing.ran)
		}
	}

	unneeded := &plantedExits{offered: []string{abandoning}, rest: "incomplete destroy failed", refusals: map[string]error{
		abandoning: authorizeUnneeded.Fail("--authorize abandon=c names Machine/c, which holds no step this destroy can leave in place", "repeat "+destroy+" without --authorize abandon=c"),
	}}
	step, _, _ := killParseStep(abandoning)
	if failures := killRunStep(unneeded.world(), step); !failsWith(failures, "the offered \""+abandoning+"\" refuses authorize.unneeded") {
		t.Fatalf("an offered command its own plan refuses as authorize.unneeded reported %q", failures)
	}

	for rest, deadEnds := range map[string]bool{"incomplete apply running": true, "removed": false} {
		silent := &plantedExits{rest: rest}
		failures, _ := killFollowExits(silent.world(), journey, end)
		if failsWith(failures, "status offers no step over the "+rest) != deadEnds || silent.asked != 1 || len(silent.ran) != 0 {
			t.Fatalf("status offering no step over %s reported %q after %d reads and running %q", rest, failures, silent.asked, silent.ran)
		}
	}
}
