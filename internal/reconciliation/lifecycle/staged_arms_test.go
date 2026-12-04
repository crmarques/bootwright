package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// providedStepCapability answers untouched for the retain-only steps it names,
// as a provided Machine's hostname and time steps do, and refuses for every
// other step it is asked about; a step it binds to hosts reaches them.
type providedStepCapability struct {
	boundTestCapability
	untouched map[string]bool
}

func (c providedStepCapability) KeptHostsRefusal(block reconciliation.Block, _ RemovalRecords, _ HostFate) KeptHostAnswer {
	if c.untouched[block.ID] {
		return UntouchedOnKeptHosts()
	}
	return RefusedOnKeptHosts("it reaches its host")
}

// providedSteps is a provided Machine enrolled by an infrastructure-services
// step, with its hostname and time steps in the machines stage, as the
// planner places them for a provided Machine.
func providedSteps(t *testing.T, hosts map[string][]string, extra ...reconciliation.BlockDefinition) *harness {
	t.Helper()
	enrollment := stagedDefinition("enrollment", reconciliation.StageInfrastructureServices)
	hostname := stagedDefinition("hostname", reconciliation.StageMachines, "enrollment")
	clock := stagedDefinition("time", reconciliation.StageMachines, "enrollment")
	for _, step := range []*reconciliation.BlockDefinition{&enrollment, &hostname, &clock} {
		step.Kind, step.Object = "Machine", "provided"
	}
	h := newPlannedHarness(t, append([]reconciliation.BlockDefinition{enrollment, hostname, clock}, extra...))
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = anyKindResolver{testResolver{capability: providedStepCapability{
			boundTestCapability: boundTestCapability{testCapability: h.capability, hosts: hosts},
			untouched:           map[string]bool{"hostname": true, "time": true},
		}}}
	})
	return h
}

// C08-F02: a provided Machine's retain-only steps answer untouched, so the
// machines and substrates floors take them back with no power target and no
// kept-power refusal, while the Machine and its enrollment stay.
func TestAProvidedMachinesRetainOnlyStepsAreTakenBackUntouched(t *testing.T) {
	t.Parallel()
	for _, floor := range []reconciliation.Stage{reconciliation.StageMachines, reconciliation.StageSubstrates} {
		t.Run(string(floor), func(t *testing.T) {
			t.Parallel()
			h := providedSteps(t, nil)
			completeApply(t, h)
			if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(floor)}, SkipConfirmation: true}); err != nil {
				t.Fatalf("destroy --from-stage %s refused: %v", floor, diagnostics.Of(err))
			}
			staged, plan := currentRecord(t, h)
			if staged.Stage == nil || !slices.Equal(staged.Stage.TakenBack, []string{"hostname", "time"}) || len(staged.Stage.KeptPower) != 0 {
				t.Fatalf("the staged destroy froze %+v over %v", staged.Stage, planIDs(plan))
			}
			for _, block := range plan.Blocks {
				if block.Inverse != nil && len(block.Inverse.KeptHosts) != 0 {
					t.Fatalf("the step %s froze kept hosts %v", block.ID, block.Inverse.KeptHosts)
				}
			}
		})
	}
}

// physicalInScope asks the Machine's own arm: a step bound to a provided
// Machine whose retain-only steps the scope takes back refuses as any kept
// Machine does, never as a physical one.
func TestAProvidedMachineIsNeverNamedPhysical(t *testing.T) {
	t.Parallel()
	h := providedSteps(t, map[string][]string{"service": {"provided"}}, stagedDefinition("service", reconciliation.StageClusters, "hostname"))
	completeApply(t, h)
	before := untouchedOf(h)
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(reconciliation.StageMachines)}, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if firstCode(err) != destroyStageKeepsHost.Code || !strings.Contains(reported[0].Message, "the step service runs on Machine/provided") || strings.Contains(reported[0].Message, "physical") {
		t.Fatalf("destroy --from-stage machines returned %v", err)
	}
	before.require(t, h)
}

type armTestCapability struct {
	*testCapability
	deletes, releases map[string]bool
}

func (c armTestCapability) DeletesMachine(block reconciliation.Block) bool {
	return c.deletes[block.ID]
}

func (c armTestCapability) ReleasesMachine(block reconciliation.Block) bool {
	return c.releases[block.ID]
}

// physicalInScope answers per arm: only the Machine whose own step in scope
// releases it is physical; a deleted virtual Machine, a provided Machine with
// a Machine-kind step in the machines stage, and a released Machine whose step
// is outside the scope are not.
func TestPhysicalInScopeAsksEachMachinesArm(t *testing.T) {
	t.Parallel()
	var definitions []reconciliation.BlockDefinition
	for _, arm := range []string{"virtual", "metal", "provided", "outside"} {
		step := stagedDefinition("machine-"+arm, reconciliation.StageMachines)
		step.Kind, step.Object = "Machine", arm
		definitions = append(definitions, step)
	}
	h := newPlannedHarness(t, definitions)
	s := h.service
	s = s.reconfigured(func(c *TestConfig) {
		c.Capabilities = anyKindResolver{testResolver{capability: armTestCapability{testCapability: h.capability,
			deletes: map[string]bool{"machine-virtual": true}, releases: map[string]bool{"machine-metal": true, "machine-outside": true}}}}
	})
	live, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(err)
	}
	scope := []string{"machine-virtual", "machine-metal", "machine-provided"}
	fleet := s.fleetOf(live, scope)
	for machine, physical := range map[string]bool{"virtual": false, "metal": true, "provided": false, "outside": false} {
		if got := fleet.physicalInScope(live, scope, machine); got != physical {
			t.Errorf("Machine/%s reads physical %t", machine, got)
		}
	}
}
