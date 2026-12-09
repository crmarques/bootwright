package reconciliation

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func staged(id string, stage Stage, dependencies ...string) BlockDefinition {
	block := definition(id, dependencies...)
	block.Stage = stage
	return block
}

// nestedPlan is the shape that makes stages a graph rather than strata: a
// KubeVirt substrate cannot exist before the hosting cluster's virtualization
// add-on, so a substrate block waits on an add-on block.
func nestedPlan(t *testing.T) Plan {
	t.Helper()
	plan, err := NewPlan(Apply, []BlockDefinition{
		staged("artifacts", StageInfrastructureServices),
		staged("provider-metal", StageSubstrates),
		staged("host-node", StageMachines, "provider-metal"),
		staged("host-cluster", StageClusters, "host-node"),
		staged("host-virtualization", StageAddOns, "host-cluster"),
		staged("provider-kubevirt", StageSubstrates, "host-virtualization"),
		staged("hub-node", StageMachines, "provider-kubevirt"),
		staged("hub-cluster", StageClusters, "hub-node"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func ids(blocks []Block) []string {
	out := make([]string, 0, len(blocks))
	for _, block := range blocks {
		out = append(out, block.ID)
	}
	return out
}

func TestStageNamesAreClosedAndCanonical(t *testing.T) {
	selection, err := ParseStages([]string{"clusters", "infrastructure-services", "clusters"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(selection.Names(), []string{"infrastructure-services", "clusters"}) {
		t.Fatalf("selection = %v", selection.Names())
	}
	if _, err := ParseStages([]string{"storage"}); err == nil {
		t.Fatal("an unknown stage was accepted")
	}
	empty := StageSelection(nil)
	for _, stage := range Stages() {
		if !empty.Selects(stage) {
			t.Fatalf("an empty selection excluded %s", stage)
		}
	}
	if selection.Selects(StageMachines) {
		t.Fatal("a selection admitted a stage it does not name")
	}
}

func TestFreshApplyRaisesStagesThroughTheResolvedGraph(t *testing.T) {
	declared := []BlockDefinition{
		staged("clients", StageController, "mirror"),
		staged("service", StageInfrastructureServices, "clients", "provider"),
		staged("provider", StageSubstrates, "host-addon"),
		staged("host-addon", StageAddOns),
		staged("mirror", StageInfrastructureServices, "mirror-host"),
		staged("mirror-host", StageMachines),
	}
	fresh, err := NewApplyPlan(declared)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		id        string
		effective Stage
		home      Stage
	}{
		{"provider", StageAddOns, StageSubstrates},
		{"service", StageAddOns, StageInfrastructureServices},
		{"mirror", StageMachines, StageInfrastructureServices},
		{"clients", StageController, StageController},
	} {
		got, _ := fresh.Block(want.id)
		if got.Stage != want.effective || got.HomeStage() != want.home {
			t.Errorf("%s has stage %s and home %s, want %s and %s", want.id, got.Stage, got.HomeStage(), want.effective, want.home)
		}
	}
	legacy, err := NewPlan(Apply, declared)
	if err != nil {
		t.Fatal(err)
	}
	if provider, _ := legacy.Block("provider"); provider.Stage != StageSubstrates || provider.DeclaredStage != "" {
		t.Fatalf("reconstructing a frozen plan moved the provider to %s", provider.Stage)
	}
}

func TestPlanRefusesABlockWithoutARecognizedStage(t *testing.T) {
	for name, stage := range map[string]Stage{"absent": "", "invented": "storage"} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewPlan(Apply, []BlockDefinition{staged("alpha", stage)}); err == nil {
				t.Fatal("a block with no recognized stage was frozen")
			}
		})
	}
}

// The stage is frozen with the block, so moving a block to another stage is a
// different plan and cannot be continued as the same operation.
func TestPlanDigestCoversTheStage(t *testing.T) {
	first, err := NewPlan(Apply, []BlockDefinition{staged("alpha", StageInfrastructureServices)})
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewPlan(Apply, []BlockDefinition{staged("alpha", StageSubstrates)})
	if err != nil {
		t.Fatal(err)
	}
	before, err := first.Digest()
	if err != nil {
		t.Fatal(err)
	}
	after, err := second.Digest()
	if err != nil || before == after {
		t.Fatalf("digests = %s and %s (%v)", before, after, err)
	}
	if !strings.Contains(string(mustEncode(t, first.Blocks[0])), `"stage":"infrastructure-services"`) {
		t.Fatal("the frozen block does not carry its stage")
	}
}

func mustEncode(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestReadyFollowsDependenciesAndStartableFiltersByStage(t *testing.T) {
	plan := nestedPlan(t)
	states := map[string]BlockState{}
	if got := ids(Ready(plan, states)); !slices.Equal(got, []string{"artifacts", "provider-metal"}) {
		t.Fatalf("ready = %v", got)
	}
	substrates, err := ParseStages([]string{"substrates"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(Startable(plan, states, Selection{Stages: substrates})); !slices.Equal(got, []string{"provider-metal"}) {
		t.Fatalf("startable = %v", got)
	}
	states["provider-metal"] = BlockDone
	if got := ids(Startable(plan, states, Selection{Stages: substrates})); len(got) != 0 {
		t.Fatalf("the kubevirt substrate started before its add-on: %v", got)
	}
	for _, id := range []string{"artifacts", "host-node", "host-cluster", "host-virtualization"} {
		states[id] = BlockDone
	}
	if got := ids(Startable(plan, states, Selection{Stages: substrates})); !slices.Equal(got, []string{"provider-kubevirt"}) {
		t.Fatalf("startable after the add-on = %v", got)
	}
}

func TestDeferralsExplainEveryPendingBlock(t *testing.T) {
	plan := nestedPlan(t)
	selection, err := ParseStages([]string{"substrates"})
	if err != nil {
		t.Fatal(err)
	}
	deferrals := Deferrals(plan, map[string]BlockState{}, Selection{Stages: selection})
	if deferrals["artifacts"].Reason != DeferredNotSelected || deferrals["artifacts"].Stage != StageInfrastructureServices {
		t.Fatalf("artifacts deferral = %+v", deferrals["artifacts"])
	}
	if _, waiting := deferrals["provider-metal"]; waiting {
		t.Fatal("a startable block was reported as deferred")
	}
	kubevirt := deferrals["provider-kubevirt"]
	if kubevirt.Reason != DeferredWaiting || kubevirt.Block != "host-virtualization" || kubevirt.Stage != StageAddOns {
		t.Fatalf("kubevirt deferral = %+v", kubevirt)
	}
}

// A removal covers what an apply started, so it destroys its done and failed
// blocks in frozen order and nothing it never started.
func TestOwnedSubsetKeepsStartedBlocksInFrozenOrder(t *testing.T) {
	plan := nestedPlan(t)
	states := map[string]BlockState{"artifacts": BlockDone, "provider-metal": BlockDone, "host-node": BlockFailed}
	owned := OwnedSubset(plan, states)
	if !slices.Equal(ids(owned.Blocks), []string{"artifacts", "provider-metal", "host-node"}) {
		t.Fatalf("owned = %v", ids(owned.Blocks))
	}
	removal, err := owned.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(removal.Blocks); !slices.Equal(got, []string{"artifacts", "host-node", "provider-metal"}) {
		t.Fatalf("removal order = %v", got)
	}
}

// A pause leaves no failed block, so a removal planned from it is unchanged by
// the failed arm above.
func TestOwnedSubsetOfAPausedApplyIsItsDoneBlocks(t *testing.T) {
	plan := nestedPlan(t)
	states := map[string]BlockState{"artifacts": BlockDone, "provider-metal": BlockDone, "host-node": BlockPending}
	if got := ids(OwnedSubset(plan, states).Blocks); !slices.Equal(got, []string{"artifacts", "provider-metal"}) {
		t.Fatalf("owned = %v", got)
	}
}

// A block permitted to begin may have changed anything up to the point it
// stopped, so an interruption that lost its outcome owns it exactly as a
// failure does. Only a block that never started is left out.
func TestOwnedSubsetKeepsBlocksWhoseOutcomeIsUnproved(t *testing.T) {
	plan := nestedPlan(t)
	for _, state := range []BlockState{BlockRunning, BlockUnknown} {
		states := map[string]BlockState{"artifacts": BlockDone, "provider-metal": state, "host-node": BlockPending}
		if got := ids(OwnedSubset(plan, states).Blocks); !slices.Equal(got, []string{"artifacts", "provider-metal"}) {
			t.Fatalf("owned with %s = %v", state, got)
		}
	}
}

// Resolving an unproved block moves it to done or failed, both of which the
// owned set already held. A removal planned before the resolution therefore
// covers exactly what it covers after, which is what lets a removal present
// its plan and then prove the outcomes it is about to take back.
func TestOwnedSubsetDoesNotMoveWhenAnUnprovedBlockResolves(t *testing.T) {
	plan := nestedPlan(t)
	before := ids(OwnedSubset(plan, map[string]BlockState{
		"artifacts": BlockDone, "provider-metal": BlockUnknown, "host-node": BlockPending,
	}).Blocks)
	for _, resolved := range []BlockState{BlockDone, BlockFailed} {
		after := ids(OwnedSubset(plan, map[string]BlockState{
			"artifacts": BlockDone, "provider-metal": resolved, "host-node": BlockPending,
		}).Blocks)
		if !slices.Equal(before, after) {
			t.Fatalf("owned moved from %v to %v when the block resolved to %s", before, after, resolved)
		}
	}
}

// A fresh removal supersedes an incomplete one over exactly what it has not
// proved gone, so a block it already removed is never attempted again.
func TestRemainingSubsetExcludesWhatARemovalProvedGone(t *testing.T) {
	plan, err := nestedPlan(t).Inverse()
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]BlockState{"host-node": BlockDone, "provider-metal": BlockFailed}
	remaining := RemainingSubset(plan, states)
	if slices.Contains(ids(remaining.Blocks), "host-node") || len(remaining.Blocks) != 7 {
		t.Fatalf("remaining = %v", ids(remaining.Blocks))
	}
}

// A selection of the controller stage, bound to a plan whose controller block
// waits for a managed artifact mirror, admits that mirror's server and fill,
// so the stage it names can finish; another block of their stage, and a
// selection without the controller stage, still wait.
func TestTheControllerStageSelectionAdmitsTheBlocksItWaitsFor(t *testing.T) {
	plan, err := NewPlan(Apply, []BlockDefinition{
		staged("controller-prerequisites", StageController),
		staged("artifact-server-mirror", StageInfrastructureServices, "controller-prerequisites"),
		staged("mirror-files-lab", StageInfrastructureServices, "artifact-server-mirror", "controller-prerequisites"),
		staged("controller-mirrored-clients", StageController, "artifact-server-mirror", "controller-prerequisites", "mirror-files-lab"),
		staged("dns-lab", StageInfrastructureServices, "controller-mirrored-clients", "controller-prerequisites"),
	})
	if err != nil {
		t.Fatal(err)
	}
	admitted := func(stages ...string) []string {
		selection, err := ParseSelection(stages, "")
		if err != nil {
			t.Fatal(err)
		}
		bound, ok := selection.Bind(plan)
		if !ok {
			t.Fatal("the selection did not bind")
		}
		var out []string
		for _, block := range plan.Blocks {
			if bound.Admits(block) {
				out = append(out, block.ID)
			}
		}
		return out
	}
	if got := admitted("controller"); !slices.Equal(got, []string{"controller-prerequisites", "artifact-server-mirror", "mirror-files-lab", "controller-mirrored-clients"}) {
		t.Fatalf("--stage controller admits %v", got)
	}
	if got := admitted("machines"); len(got) != 0 {
		t.Fatalf("--stage machines admits %v", got)
	}
	if got := admitted(); len(got) != len(plan.Blocks) {
		t.Fatalf("no selection admits %v", got)
	}
}

func TestTargetSelectionFollowsNestedPrerequisitesAndRequiresBothReplicationOwners(t *testing.T) {
	t.Parallel()
	makeBlock := func(id, kind, object string, stage Stage, dependencies ...string) BlockDefinition {
		return BlockDefinition{ID: id, Description: id, Kind: kind, Object: object, Stage: stage,
			Implementation: "fixture", ContentDigest: strings.Repeat("a", 64), Request: json.RawMessage("{}"),
			Dependencies: dependencies}
	}
	replication := makeBlock("replication", "CephReplication", "copy", StageClusters, "storage", "peer")
	replication.ClusterOwners = []string{"peer", "storage"}
	virt := makeBlock("virtualization", "ClusterAddonBinding", "host.virtualization", StageAddOns, "host")
	virt.ClusterOwners = []string{"host"}
	plan, err := NewPlan(Apply, []BlockDefinition{
		makeBlock("metal", "Machine", "metal", StageMachines),
		makeBlock("host", "OpenShiftCluster", "host", StageClusters, "metal"),
		virt,
		makeBlock("provider", "InfraProvider", "provider", StageSubstrates, "virtualization"),
		makeBlock("guest-vm", "Machine", "guest-vm", StageMachines, "provider"),
		makeBlock("guest", "OpenShiftCluster", "guest", StageClusters, "guest-vm"),
		makeBlock("storage", "CephCluster", "storage", StageClusters),
		makeBlock("peer", "CephCluster", "peer", StageClusters),
		replication,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		clusters, machines, stages, want []string
	}{
		{clusters: []string{"guest"}, want: []string{"guest", "guest-vm", "host", "metal", "provider", "virtualization"}},
		{machines: []string{"guest-vm"}, want: []string{"guest-vm", "host", "metal", "provider", "virtualization"}},
		{clusters: []string{"storage"}, want: []string{"storage"}},
		{clusters: []string{"peer", "storage"}, want: []string{"peer", "replication", "storage"}},
		{clusters: []string{"guest"}, stages: []string{"clusters"}, want: []string{"guest", "host"}},
	} {
		selection, _ := ParseSelection(tc.stages, "")
		selection, err = selection.WithTargets(tc.clusters, tc.machines)
		if err != nil {
			t.Fatal(err)
		}
		selection, ok := selection.Bind(plan)
		if !ok || len(selection.MissingTargets(plan)) != 0 {
			t.Fatalf("selection failed for %+v", tc)
		}
		var ids []string
		for _, block := range plan.Blocks {
			if selection.Admits(block) {
				ids = append(ids, block.ID)
			}
		}
		slices.Sort(ids)
		if !slices.Equal(ids, tc.want) {
			t.Fatalf("%+v admitted %v", tc, ids)
		}
	}
}

// A done step whose effect leaves with a step that is not done stays in the
// remaining removal, behind what it followed, so a replacement plans it again
// under its own coverage; a done step with nothing pending stays out.
func TestRemainingSubsetReopensADoneStepLeavingWithAPendingOne(t *testing.T) {
	storage := staged("storage", StageClusters)
	storage.Inverse = &Inverse{LeavesWith: []string{"machine"}}
	plan, err := NewPlan(Destroy, []BlockDefinition{
		staged("pool", StageClusters), storage,
		staged("machine", StageMachines, "pool", "storage"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for state, reopens := range map[BlockState]bool{BlockFailed: true, BlockPending: true, BlockDone: false} {
		remaining := RemainingSubset(plan, map[string]BlockState{"pool": BlockDone, "storage": BlockDone, "machine": state})
		if got := slices.Contains(ids(remaining.Blocks), "storage"); got != reopens || slices.Contains(ids(remaining.Blocks), "pool") {
			t.Fatalf("with the Machine step %s the remaining removal is %v, want storage %t", state, ids(remaining.Blocks), reopens)
		}
		if machine, found := remaining.Block("machine"); reopens && (!found || !slices.Equal(machine.Dependencies, []string{"storage"})) {
			t.Fatalf("the Machine step follows %v, want the reopened step", machine.Dependencies)
		}
	}
}

// A done step that does not itself retire with its hosts, but one of whose
// effects leaves with a step not yet done, is still leaving (Inverse.Leaving),
// so the remaining removal reopens it exactly as the fold holds it, and a
// replacement plans it again under its own coverage.
func TestRemainingSubsetReopensADoneStepAnEffectOfWhichLeavesWithAPendingOne(t *testing.T) {
	install := staged("install", StageClusters)
	install.Inverse = &Inverse{Effects: []LocatedEffect{{Class: EffectData, Location: RootOf("m"), Object: "the installed operating system of m",
		Disposition: Disposition{Kind: DispositionLeavesWith, Blocks: []string{"machine"}}}}}
	plan, err := NewPlan(Destroy, []BlockDefinition{install, staged("machine", StageMachines, "install")})
	if err != nil {
		t.Fatal(err)
	}
	held, _ := plan.Block("install")
	if LifeAfter(LifeRealized, Destroy, BlockDone, EffectCompleted, held.Inverse) != LifeLeaving {
		t.Fatalf("the fold does not read the step as leaving: %v", held.Inverse.Leaving())
	}
	for state, reopens := range map[BlockState]bool{BlockFailed: true, BlockPending: true, BlockDone: false} {
		remaining := RemainingSubset(plan, map[string]BlockState{"install": BlockDone, "machine": state})
		if got := slices.Contains(ids(remaining.Blocks), "install"); got != reopens {
			t.Fatalf("with the Machine step %s the remaining removal is %v, want install %t", state, ids(remaining.Blocks), reopens)
		}
	}
}

func TestAdmitStartRefusesAnUnsettledDependencyOrAForeignState(t *testing.T) {
	plan, err := NewPlan(Apply, []BlockDefinition{
		definition("alpha"),
		definition("bravo"),
		definition("charlie", "bravo", "alpha"),
	})
	if err != nil {
		t.Fatal(err)
	}
	charlie, _ := plan.Block("charlie")
	first := ""
	for _, block := range plan.Blocks {
		if block.ID == "alpha" || block.ID == "bravo" {
			first = block.ID
			break
		}
	}
	second := map[string]string{"alpha": "bravo", "bravo": "alpha"}[first]
	all := []BlockState{BlockPending, BlockRunning, BlockFailed, BlockUnknown, BlockDone}
	for _, own := range all {
		for _, dependency := range all {
			states := BlockStates{"charlie": own, "alpha": dependency, "bravo": dependency}
			got := AdmitStart(plan, states, charlie)
			want := StartRefusal{}
			switch {
			case own != BlockPending && own != BlockFailed:
				want = StartRefusal{State: own}
			case dependency != BlockDone:
				want = StartRefusal{State: dependency, WaitsOn: first}
			}
			if got != want {
				t.Errorf("own %s, dependencies %s: AdmitStart = %+v, want %+v", own, dependency, got, want)
			}
		}
	}
	states := BlockStates{"charlie": BlockPending, first: BlockDone, second: BlockRunning}
	if got := AdmitStart(plan, states, charlie); got != (StartRefusal{State: BlockRunning, WaitsOn: second}) {
		t.Errorf("with %s done, AdmitStart = %+v, want it waiting on %s", first, got, second)
	}
	alpha, _ := plan.Block("alpha")
	if got := AdmitStart(plan, BlockStates{}, alpha); got != (StartRefusal{}) {
		t.Errorf("a pending root is refused: %+v", got)
	}
}
