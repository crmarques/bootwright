package lifecycle

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// serviceUsingCapability declares, per block, the service kinds whose frozen
// dependencies it keeps using, as the time, installation and cluster install
// bindings do.
type serviceUsingCapability struct {
	*consumingTestCapability
	uses   map[string][]string
	probed *sync.Map
}

func (c serviceUsingCapability) Quiescent(ctx context.Context, probe Probe) (Quiescence, error) {
	c.probed.Store(probe.Block.ID, probe.Consumers)
	return c.consumingTestCapability.Quiescent(ctx, probe)
}

func (c serviceUsingCapability) UsedServiceKinds(block reconciliation.Block) ([]string, error) {
	return c.uses[block.ID], nil
}

// serviceEdgeHarness puts the consumer on the realized Machine ocp-01, which
// the removal neither deletes nor releases, and has it read no produced input,
// so only a declared service edge leads from storage to it.
func serviceEdgeHarness(t *testing.T) (*harness, serviceUsingCapability) {
	t.Helper()
	h, c, machines := releasedConsumerHarness(t, true)
	machines.releases["node"], c.removes["node"] = false, false
	c.homes = map[string]reconciliation.ObjectRef{"consumer": {Kind: "ArtifactServer", Object: "cluster"}}
	c.nodes = map[string][]string{"cluster": {"ocp-01"}}
	user := serviceUsingCapability{consumingTestCapability: c, uses: map[string][]string{}, probed: &sync.Map{}}
	h.reconfigure(func(cfg *TestConfig) {
		cfg.Capabilities = keptResolver{
			{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}:                                       user,
			{Kind: "Machine", Implementation: "artifact-server-nginx-v1", Family: reconciliation.ManagedMachineFamily}: machines,
		}
	})
	return h, user
}

const keptServicePair = "ArtifactServer/consumer consumes ArtifactServer/storage"

// The phase's temporary guard, owed to WP8.54: a fresh destroy that starts a
// removal refuses destroy.consumer-survives before registration, in its
// preview too, while a consumer on a kept managed Machine uses a service it
// takes back through a declared edge, and the apply warned of exactly that.
func TestADestroyRefusesAKeptManagedServiceConsumerWhenItStartsARemoval(t *testing.T) {
	t.Parallel()
	h, user := serviceEdgeHarness(t)
	user.uses["consumer"] = []string{"ArtifactServer"}
	preview, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || !slices.ContainsFunc(preview.Warnings, func(d diagnostics.Diagnostic) bool {
		return d.Code == "plan.consumer-outlives-destroy" && strings.Contains(d.Message, "refuses before registration while "+keptServicePair+" and outlives")
	}) {
		t.Fatalf("apply plan warnings = %+v (%v)", preview.Warnings, err)
	}
	completeApply(t, h)
	user.admitted = true
	before, _ := durableOperation(t, h)
	_, err = h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName, Readiness: true})
	if firstCode(err) != "destroy.consumer-survives" || !strings.Contains(diagnostics.Of(err)[0].Message, keptServicePair+" and survives this destroy") {
		t.Fatalf("the destroy preview = %+v", diagnostics.Of(err))
	}
	_, err = destroy(h)
	after, _ := durableOperation(t, h)
	if firstCode(err) != "destroy.consumer-survives" || !strings.Contains(diagnostics.Of(err)[0].Message, keptServicePair+" and survives this destroy") ||
		len(h.capability.destroys) != 0 || after.ID != before.ID {
		t.Fatalf("a kept managed service consumer admitted the destroy: %v (%+v)", h.capability.destroys, diagnostics.Of(err))
	}
}

// The guard runs only where a destroy starts a removal: a destroy that
// continues an earlier one does not run it, and the frozen removal holds no
// service edge as a survivor.
func TestTheServiceEdgeGuardSkipsAContinuedDestroy(t *testing.T) {
	t.Parallel()
	h, user := serviceEdgeHarness(t)
	completeApply(t, h)
	user.admitted = true
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if _, err := destroy(h); err == nil {
		t.Fatal("the seeded removal failure did not fire")
	}
	ran := len(h.capability.destroys)
	user.uses["consumer"] = []string{"ArtifactServer"}
	_, err := destroy(h)
	if firstCode(err) == "destroy.consumer-survives" || len(h.capability.destroys) == ran {
		t.Fatalf("the guard refused a continued destroy: %+v", diagnostics.Of(err))
	}
	applied, err := reconciliation.NewPlan(reconciliation.Apply, consumerDefinitions())
	if err != nil {
		t.Fatal(err)
	}
	removal, err := applied.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	if survivors := h.service.computePhases(removal).survivors; len(survivors) != 0 {
		t.Fatalf("a service edge entered the frozen survivor fold: %v", survivors)
	}
}

// E6-05: a HostBound provider whose hosts outlive the removal, so it is not
// retired with them, still refuses while a produced-input consumer on a kept
// node reads it.
func TestANonRetiringHostBoundProviderRefusesASurvivingConsumer(t *testing.T) {
	t.Parallel()
	h, c, machines := consumerHarness(t)
	consumed(c)
	c.removes["node"], machines.deletes["node"] = false, false
	c.removes["machine"], machines.deletes["machine"] = false, false
	applied, err := reconciliation.NewPlan(reconciliation.Apply, consumerDefinitions())
	if err != nil {
		t.Fatal(err)
	}
	removal, err := applied.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	phases := h.service.computePhases(removal)
	if phases.retired["storage"] || len(phases.survivors["storage"]) == 0 {
		t.Fatalf("a non-retiring HostBound provider = retired %v, survivors %v", phases.retired, phases.survivors)
	}
	if err := survivorRefusal(removal.Blocks, phases.survivors); firstCode(err) != "destroy.consumer-survives" {
		t.Fatalf("a surviving consumer of a non-retiring provider = %v", err)
	}
}

// providedNode holds ocp-01's hardware claim instead of realizing it, so
// ocp-01 is a provided host the destroy keeps.
type providedNode struct{ releasingMachine }

func (m providedNode) Facts(block reconciliation.Block) (Facts, error) {
	return claimedFacts(m.deletingMachine.Facts(block))
}

// OD40 warn: a consumer on a provided host is outside the guarantee, so the
// fresh destroy runs, and its preview and its result name the host, the step
// and the service it keeps using.
func TestAProvidedServiceConsumerIsNamedAndTheDestroyRuns(t *testing.T) {
	t.Parallel()
	h, user := serviceEdgeHarness(t)
	machines := providedNode{}
	h.reconfigure(func(cfg *TestConfig) {
		resolver := cfg.Capabilities.(keptResolver)
		for binding, capability := range resolver {
			if binding.Kind == "Machine" {
				machines.releasingMachine = capability.(releasingMachine)
				resolver[binding] = machines
			}
		}
	})
	user.uses["consumer"] = []string{"ArtifactServer"}
	completeApply(t, h)
	user.admitted = true
	named := func(warnings []diagnostics.Diagnostic) bool {
		return slices.ContainsFunc(warnings, func(d diagnostics.Diagnostic) bool {
			return d.Code == "plan.consumer-outlives-destroy" &&
				strings.Contains(d.Message, "removes ArtifactServer/storage while Machine/ocp-01, which that destroy keeps, still uses it through ")
		})
	}
	preview, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName, Readiness: true})
	if err != nil || !named(preview.Warnings) {
		t.Fatalf("the destroy preview = %+v (%+v)", preview, diagnostics.Of(err))
	}
	result, err := destroy(h)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || !named(result.Warnings) {
		t.Fatalf("the destroy = %+v (%+v)", result, diagnostics.Of(err))
	}
	consumers, _ := user.probed.Load("storage")
	if found, _ := consumers.([]SurvivingConsumer); len(found) != 1 || found[0].Machine != "ocp-01" || found[0].Consumer.Object != "consumer" {
		t.Fatalf("the provider's quiescence probe named %+v", consumers)
	}
}
