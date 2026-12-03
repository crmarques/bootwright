package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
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
// cleans what it placed on the survivors it names.
type cleaningStep struct {
	*retiringTestCapability
	cleans []string
}

func (c cleaningStep) CleansSurvivors(reconciliation.Block) ([]string, error) { return c.cleans, nil }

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

func survivorResolver(c *retiringTestCapability, cleans []string) familyResolver {
	return familyResolver{
		boundResolver: boundResolver{
			{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: cleaningStep{c, cleans},
			{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}:        machineBinding{c},
			{Kind: "Machine", Implementation: hardwareImplementation}:            machineBinding{c},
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
		cleans   []string
		leaves   bool
		survives []reconciliation.Survivor
	}{
		"a provided host is left":                   {claimed: true, leaves: true, survives: []reconciliation.Survivor{{Machine: "arbiter"}}},
		"a provided host the step itself cleans":    {claimed: true, cleans: []string{"arbiter"}, leaves: true, survives: []reconciliation.Survivor{{Machine: "arbiter", RemovedBy: "storage"}}},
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
	for name, move := range map[string]func(*retiringTestCapability, *[]string){
		"another survivor set":       func(c *retiringTestCapability, _ *[]string) { c.hosts["storage"] = []string{"rhel-01"} },
		"another left-effect answer": func(_ *retiringTestCapability, cleans *[]string) { *cleans = []string{"arbiter"} },
	} {
		t.Run(name, func(t *testing.T) {
			h := newPlannedHarness(t, providedDefinitions(true))
			c := &retiringTestCapability{
				onlineTestCapability: &onlineTestCapability{testCapability: h.capability, online: map[string]bool{"storage": true}},
				hosts:                map[string][]string{"storage": {"arbiter", "rhel-01"}},
				removes:              map[string]bool{"machine": true},
			}
			cleans := []string{}
			resolver := survivorResolver(c, nil)
			step := &cleaningStep{c, cleans}
			resolver.boundResolver[CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}] = cleaningRef{step}
			h.service.capabilities = resolver
			completeApply(t, h)
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			requireFired(t, func() error { _, err := destroy(h); return err }())
			registered, _ := durableOperation(t, h)
			if storage, _ := frozenPlan(t, h, registered.ID).Block("storage"); storage.Inverse == nil || len(storage.Inverse.Survivors) != 1 {
				t.Fatalf("the removal froze %+v", storage.Inverse)
			}
			move(c, &step.cleans)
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

// cleaningRef reads its cleaned survivors through a pointer, so a test moves
// the answer after the removal froze it.
type cleaningRef struct{ *cleaningStep }

func (c cleaningRef) CleansSurvivors(reconciliation.Block) ([]string, error) {
	return c.cleaningStep.cleans, nil
}
