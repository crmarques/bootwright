package lifecycle

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	hostuse "github.com/crmarques/bootwright/internal/reconciliation/capability"
)

// familyResolver resolves as boundResolver does and lists each binding in
// the family the test names, as production bindings carry theirs.
type familyResolver struct {
	boundResolver
	families map[CapabilityBinding]string
}

func (r familyResolver) Bindings() []CapabilityBinding {
	bindings := r.boundResolver.Bindings()
	for index, binding := range bindings {
		bindings[index].Family = r.families[binding]
	}
	return bindings
}

// cleaningStep is the host-bound step of a cluster whose own removal also
// cleans what was placed on the survivors it names, for each block.
type cleaningStep struct {
	*retiringTestCapability
	cleans map[string][]string
}

func (c cleaningStep) CleansSurvivors(block reconciliation.Block) ([]string, error) {
	return c.cleans[block.ID], nil
}

// underReporting answers Hosts with fewer Machines than its HostBound answer.
type underReporting struct {
	cleaningStep
	reported []string
}

func (c underReporting) Hosts(reconciliation.Block) ([]hostuse.HostUse, error) {
	return placedOn(c.reported, nil)
}

// abandoningClaim offers abandonment of a provided Machine's hardware claim.
type abandoningClaim struct{ machineBinding }

func (abandoningClaim) AbandonsMachine(block reconciliation.Block) bool { return block.ID == "claim" }

func (abandoningClaim) Abandon(_ context.Context, block reconciliation.Block) (Removal, error) {
	return Removal{Description: "leave " + block.ID + " in place", Impacts: []string{"abandon " + block.ID}, Retains: []string{"the server, left in place"}, Consumes: []string{}}, nil
}

const hardwareImplementation = "machine-hardware-v1"

// providedDefinitions add to the hosted shape a provided Machine "arbiter"
// whose hardware claim the plan holds, as an enrolled tiebreaker's is.
func providedDefinitions(claimed bool) []reconciliation.BlockDefinition {
	definitions := hostedDefinitions()
	if claimed {
		claim := onMachine(stagedDefinition("claim", reconciliation.StageInfrastructureServices), "arbiter")
		claim.Implementation = hardwareImplementation
		definitions = append(definitions, claim)
	}
	return definitions
}

func survivorResolver(c *retiringTestCapability, cleans map[string][]string) familyResolver {
	return familyResolver{
		boundResolver: boundResolver{
			{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: cleaningStep{c, cleans},
			{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}:        machineBinding{c},
			{Kind: "Machine", Implementation: hardwareImplementation}:            abandoningClaim{machineBinding{c}},
		},
		families: map[CapabilityBinding]string{{Kind: "Machine", Implementation: hardwareImplementation}: reconciliation.HardwareClaimFamily},
	}
}

// A host-bound step whose hosts are an installed Machine this removal deletes
// and a provided Machine whose hardware claim the plan holds leaves with the
// installed host, and the plan freezes the provided host as a survivor with
// what is left on it, or the step that removes it there; a host whose role
// the plan cannot derive still needs a witness, so the step takes back its
// own effect.
func TestAProvidedHostSurvivesAndNeedsNoWitness(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		claimed  bool
		cleans   map[string][]string
		leaves   bool
		survives []reconciliation.Survivor
	}{
		"a provided host is left":                   {claimed: true, leaves: true, survives: []reconciliation.Survivor{{Machine: "arbiter"}}},
		"a provided host the step itself cleans":    {claimed: true, cleans: map[string][]string{"storage": {"arbiter"}}, leaves: true, survives: []reconciliation.Survivor{{Machine: "arbiter", RemovedBy: "storage"}}},
		"a host of no derived role needs a witness": {},
	} {
		t.Run(name, func(t *testing.T) {
			applied, err := reconciliation.NewPlan(reconciliation.Apply, providedDefinitions(test.claimed))
			if err != nil {
				t.Fatal(err)
			}
			c := &retiringTestCapability{
				onlineTestCapability: &onlineTestCapability{testCapability: &testCapability{}},
				hosts:                map[string][]string{"storage": {"arbiter", "rhel-01"}},
				removes:              map[string]bool{"machine": true},
			}
			preview, err := RemovalPreview(context.Background(), survivorResolver(c, test.cleans), applied, nil)
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			storage, _ := preview.Plan.Block("storage")
			if leaves := slices.Equal(preview.LeavesWith["storage"], []string{"machine"}); leaves != test.leaves {
				t.Fatalf("the step leaves with %v, want leaving %t", preview.LeavesWith["storage"], test.leaves)
			}
			var frozen []reconciliation.Survivor
			if storage.Inverse != nil {
				frozen = storage.Inverse.Survivors
			}
			if !slices.Equal(frozen, test.survives) {
				t.Fatalf("the step froze survivors %+v, want %+v", frozen, test.survives)
			}
		})
	}
}

// A continuation whose build computes another survivor set or another
// answer for what is left on a survivor refuses before any effect.
func TestAContinuationWithMovedSurvivorsRefusesBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	for name, move := range map[string]func(*retiringTestCapability, map[string][]string){
		"another survivor set":       func(c *retiringTestCapability, _ map[string][]string) { c.hosts["storage"] = []string{"rhel-01"} },
		"another left-effect answer": func(_ *retiringTestCapability, cleans map[string][]string) { cleans["storage"] = []string{"arbiter"} },
	} {
		t.Run(name, func(t *testing.T) {
			h := newPlannedHarness(t, providedDefinitions(true))
			c := &retiringTestCapability{
				onlineTestCapability: &onlineTestCapability{testCapability: h.capability, online: map[string]bool{"storage": true}},
				hosts:                map[string][]string{"storage": {"arbiter", "rhel-01"}},
				removes:              map[string]bool{"machine": true},
			}
			cleans := map[string][]string{}
			h.service.capabilities = survivorResolver(c, cleans)
			completeApply(t, h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			requireFired(t, func() error { _, err := destroy(h); return err }())
			registered, _ := durableOperation(t, h)
			if storage, _ := frozenPlan(t, h, registered.ID).Block("storage"); storage.Inverse == nil || len(storage.Inverse.Survivors) != 1 {
				t.Fatalf("the removal froze %+v", storage.Inverse)
			}
			move(c, cleans)
			calls := len(h.capability.calls)
			_, err := destroy(h)
			if firstCode(err) != "destroy.inverse-moved" || len(h.capability.calls) != calls {
				t.Fatalf("a moved survivor answer = %v after calls %v", diagnostics.Of(err), h.capability.calls[calls:])
			}
			if reported := diagnostics.Of(err)[0]; !strings.Contains(reported.Message, "surviving hosts arbiter (left)") {
				t.Fatalf("refusal = %+v, want the frozen survivor named", reported)
			}
		})
	}
}

// A host whose Machine block the plan holds in the managed family is
// installed even where the plan also holds a hardware claim for it, so it
// still needs a witness and never survives; a host the HostBound answer names
// that the Hosts answer omits needs a witness too.
func TestAnInstalledOrUnreportedHostNeedsAWitness(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		removes  bool
		reported []string
		leaves   bool
		survives []reconciliation.Survivor
	}{
		"an installed host its removal deletes": {removes: true, leaves: true, survives: []reconciliation.Survivor{{Machine: "arbiter"}}},
		"an installed host no removal takes":    {survives: []reconciliation.Survivor{{Machine: "arbiter", RemovedBy: "storage"}}},
		"a host the Hosts answer omits":         {removes: true, reported: []string{"arbiter", "rhel-01"}, survives: []reconciliation.Survivor{{Machine: "arbiter", RemovedBy: "storage"}}},
	} {
		t.Run(name, func(t *testing.T) {
			definitions := providedDefinitions(true)
			rhelClaim := onMachine(stagedDefinition("rhel-claim", reconciliation.StageInfrastructureServices), "rhel-01")
			rhelClaim.Implementation = hardwareImplementation
			applied, err := reconciliation.NewPlan(reconciliation.Apply, append(definitions, rhelClaim))
			if err != nil {
				t.Fatal(err)
			}
			c := &retiringTestCapability{
				onlineTestCapability: &onlineTestCapability{testCapability: &testCapability{}},
				hosts:                map[string][]string{"storage": {"arbiter", "rhel-01"}},
				removes:              map[string]bool{"machine": test.removes},
			}
			if test.reported != nil {
				c.hosts["storage"] = []string{"arbiter", "ghost", "rhel-01"}
			}
			resolver := survivorResolver(c, nil)
			resolver.families[CapabilityBinding{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}] = reconciliation.ManagedMachineFamily
			if test.reported != nil {
				resolver.boundResolver[CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}] = underReporting{cleaningStep{c, nil}, test.reported}
			}
			preview, err := RemovalPreview(context.Background(), resolver, applied, nil)
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			if leaves := len(preview.LeavesWith["storage"]) != 0; leaves != test.leaves {
				t.Fatalf("the step leaves with %v, want leaving %t", preview.LeavesWith["storage"], test.leaves)
			}
			storage, _ := preview.Plan.Block("storage")
			if storage.Inverse == nil || !slices.Equal(storage.Inverse.Survivors, test.survives) {
				t.Fatalf("the step froze %+v, want survivors %+v", storage.Inverse, test.survives)
			}
		})
	}
}

// A retired step's effects on a provided host are removed by a later step of
// the removal that it leads to and whose own removal cleans that host, as a
// Ceph cluster block's tiebreaker cleanup takes back every step of its
// cluster there; with no such step they are left.
func TestALaterCleanerRemovesARetiredStepsEffectsOnASurvivor(t *testing.T) {
	t.Parallel()
	definitions := []reconciliation.BlockDefinition{
		stagedDefinition("host", reconciliation.StageSubstrates),
		onMachine(stagedDefinition("machine", reconciliation.StageMachines, "host"), "rhel-01"),
		onMachine(stagedDefinition("installation", reconciliation.StageClusters, "machine"), "rhel-01"),
		stagedDefinition("cluster", reconciliation.StageClusters, "installation"),
		stagedDefinition("storage", reconciliation.StageClusters, "cluster"),
	}
	claim := onMachine(stagedDefinition("claim", reconciliation.StageInfrastructureServices), "arbiter")
	claim.Implementation = hardwareImplementation
	applied, err := reconciliation.NewPlan(reconciliation.Apply, append(definitions, claim))
	if err != nil {
		t.Fatal(err)
	}
	for name, cleans := range map[string]map[string][]string{
		"the cluster cleans the survivor": {"cluster": {"arbiter"}},
		"no step cleans it":               nil,
	} {
		c := &retiringTestCapability{
			onlineTestCapability: &onlineTestCapability{testCapability: &testCapability{}},
			hosts:                map[string][]string{"storage": {"arbiter", "rhel-01"}, "cluster": {"arbiter", "rhel-01"}},
			removes:              map[string]bool{"machine": true},
		}
		preview, err := RemovalPreview(context.Background(), survivorResolver(c, cleans), applied, nil)
		if err != nil {
			t.Fatal(diagnostics.Of(err))
		}
		want := ""
		if cleans != nil {
			want = "cluster"
		}
		for _, id := range []string{"storage", "cluster"} {
			block, _ := preview.Plan.Block(id)
			if len(preview.LeavesWith[id]) == 0 || block.Inverse == nil || !slices.Equal(block.Inverse.Survivors, []reconciliation.Survivor{{Machine: "arbiter", RemovedBy: want}}) {
				t.Fatalf("%s: %s leaves with %v and froze %+v, want arbiter removed by %q", name, id, preview.LeavesWith[id], block.Inverse, want)
			}
		}
	}
}

// An abandonment of a provided Machine admits a destroy whose steps only
// leave their effects there, and refuses before registration one where a
// step that cannot be abandoned still reaches it to clean what it placed.
func TestAnAbandonedSurvivorRefusesOnlyWhereAStepStillCleansIt(t *testing.T) {
	t.Parallel()
	for name, cleans := range map[string]map[string][]string{"left": nil, "cleaned": {"storage": {"arbiter"}}} {
		t.Run(name, func(t *testing.T) {
			h := newPlannedHarness(t, providedDefinitions(true))
			c := &retiringTestCapability{
				onlineTestCapability: &onlineTestCapability{testCapability: h.capability},
				hosts:                map[string][]string{"storage": {"arbiter", "rhel-01"}},
				removes:              map[string]bool{"machine": true},
			}
			h.service.capabilities = survivorResolver(c, maps.Clone(cleans))
			completeApply(t, h)
			_, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Relaxations: map[string]string{"arbiter": Abandon}})
			if cleans == nil {
				if err != nil {
					t.Fatalf("an abandonment of a host every step leaves refused: %v", diagnostics.Of(err))
				}
				return
			}
			if firstCode(err) != "destroy.abandon-unsafe" || !strings.Contains(diagnostics.Of(err)[0].Message, "storage") {
				t.Fatalf("an abandonment of a host a step cleans = %v", diagnostics.Of(err))
			}
		})
	}
}
