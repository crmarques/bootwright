package lifecycle

import (
	"context"
	"errors"
	"maps"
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
	uses    map[string][]string
	probed  *sync.Map
	failing map[string]bool
}

func (c serviceUsingCapability) Quiescent(ctx context.Context, probe Probe) (Quiescence, error) {
	c.probed.Store(probe.Block.ID, probe)
	return c.consumingTestCapability.Quiescent(ctx, probe)
}

func (c serviceUsingCapability) UsedServiceKinds(block reconciliation.Block) ([]string, error) {
	if c.failing[block.ID] {
		return nil, errors.New("unreadable service use")
	}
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
	user := serviceUsingCapability{consumingTestCapability: c, uses: map[string][]string{}, probed: &sync.Map{}, failing: map[string]bool{}}
	h.reconfigure(func(cfg *TestConfig) {
		cfg.Capabilities = keptResolver{
			{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}:                                       user,
			{Kind: "Machine", Implementation: "artifact-server-nginx-v1", Family: reconciliation.ManagedMachineFamily}: machines,
		}
	})
	return h, user
}

const keptServicePair = "ArtifactServer/consumer consumes ArtifactServer/storage"

// A fresh destroy refuses destroy.consumer-survives before registration, in
// its preview and in the removal preview too, while a consumer on a kept
// managed Machine uses a service it takes back through a declared edge, and
// the apply warned of exactly that.
func TestAKeptManagedServiceConsumerRefusesOnEveryInvocation(t *testing.T) {
	t.Parallel()
	h, user := serviceEdgeHarness(t)
	user.uses["consumer"] = []string{"ArtifactServer"}
	preview, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || !slices.ContainsFunc(preview.Warnings, func(d diagnostics.Diagnostic) bool {
		return d.Code == "plan.consumer-outlives-destroy" && strings.Contains(d.Message, "refuses before registration while "+keptServicePair+" and outlives")
	}) {
		t.Fatalf("apply plan warnings = %+v (%v)", preview.Warnings, err)
	}
	if removal, err := RemovalPreview(context.Background(), h.service.capabilities, appliedConsumers(t), nil); err != nil || firstCode(removal.SurvivorRefusal) != "destroy.consumer-survives" {
		t.Fatalf("the removal preview = %v (%v)", removal.SurvivorRefusal, err)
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

// The same fold runs when a destroy continues: a consumer that starts using a
// service the removal takes back, on a kept managed Machine, refuses the
// continuation before any further removal runs.
func TestAContinuedDestroyRefusesANewlyKeptManagedServiceConsumer(t *testing.T) {
	t.Parallel()
	h, user := serviceEdgeHarness(t)
	completeApply(t, h)
	user.admitted = true
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if _, err := destroy(h); err == nil {
		t.Fatal("the seeded removal failure did not fire")
	}
	probed, _ := user.probed.Load("storage")
	if probe, _ := probed.(Probe); !slices.Equal(probe.Machines, []string{"ocp-01", "rhel-01"}) {
		t.Fatalf("the storage probe names the removed Machines %v", probe.Machines)
	}
	ran := len(h.capability.destroys)
	user.uses["consumer"] = []string{"ArtifactServer"}
	_, err := destroy(h)
	if firstCode(err) != "destroy.consumer-survives" || len(h.capability.destroys) != ran {
		t.Fatalf("a continued destroy admitted a kept managed consumer: %+v, %d removals after %d", diagnostics.Of(err), len(h.capability.destroys), ran)
	}
}

func appliedConsumers(t *testing.T) reconciliation.Plan {
	t.Helper()
	applied, err := reconciliation.NewPlan(reconciliation.Apply, consumerDefinitions())
	if err != nil {
		t.Fatal(err)
	}
	return applied
}

func consumerRemoval(t *testing.T) reconciliation.Plan {
	t.Helper()
	applied, err := reconciliation.NewPlan(reconciliation.Apply, consumerDefinitions())
	if err != nil {
		t.Fatal(err)
	}
	removal, err := applied.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	return removal
}

// A service edge joins the one fold: a consumer on a kept managed Machine
// survives its own provider alone, without unretiring any block or moving the
// Machines the removal takes, and adds no retained line.
func TestAServiceEdgeJoinsTheFrozenRemoval(t *testing.T) {
	t.Parallel()
	h, user := serviceEdgeHarness(t)
	removal := consumerRemoval(t)
	before := h.service.computePhases(removal)
	user.uses["consumer"] = []string{"ArtifactServer"}
	if machines := h.service.removedMachines(removal); !slices.Equal(machines, []string{"ocp-01", "rhel-01"}) {
		t.Fatalf("the removal's realized Machines = %v", machines)
	}
	after := h.service.computePhases(removal)
	if !slices.ContainsFunc(after.survivors["storage"], func(found SurvivingConsumer) bool {
		return found.Consumer.Object == "consumer" && found.Machine == "ocp-01"
	}) ||
		!maps.Equal(before.retired, after.retired) || !maps.Equal(before.machines, after.machines) || len(after.outlived) != 0 {
		t.Fatalf("a kept managed service edge folded as survivors %v, retired %v to %v, outlived %v", after.survivors, before.retired, after.retired, after.outlived)
	}
}

// A service use or a consumer location the removal cannot read counts as a
// consumer on a kept managed Machine, as an unreadable produced input does: the
// fold refuses rather than skipping the edge.
func TestAnUnreadableServiceUseOrLocationCountsAsSurviving(t *testing.T) {
	t.Parallel()
	h, user := serviceEdgeHarness(t)
	removal := consumerRemoval(t)
	user.failing["consumer"] = true
	if err := survivorRefusal(removal.Blocks, h.service.computePhases(removal).survivors); firstCode(err) != "destroy.consumer-survives" {
		t.Fatalf("an unreadable service use = %v", err)
	}
	user.failing["consumer"] = false
	user.uses["consumer"] = []string{"ArtifactServer"}
	user.homes["consumer"] = reconciliation.ObjectRef{}
	if err := survivorRefusal(removal.Blocks, h.service.computePhases(removal).survivors); firstCode(err) != "destroy.consumer-survives" {
		t.Fatalf("an unlocated consumer = %v", err)
	}
}

// OD40 warns: a produced-input consumer on a provided host no longer refuses.
// Its provider retires as its witnesses decide, the apply warns of it, and the
// frozen consumer step holds one engine-written retained line naming the host,
// the consumer and the provider.
func TestAProvidedProducedInputConsumerIsRetainedAndWarned(t *testing.T) {
	t.Parallel()
	h, user := serviceEdgeHarness(t)
	providedConsumer(h)
	consumed(user.consumingTestCapability)
	assertProvidedLine(t, h, "ArtifactServer/storage")
}

// A provided service consumer gets the same frozen line and warning.
func TestAProvidedServiceConsumerIsRetainedAndWarned(t *testing.T) {
	t.Parallel()
	h, user := serviceEdgeHarness(t)
	providedConsumer(h)
	user.uses["consumer"] = []string{"ArtifactServer"}
	assertProvidedLine(t, h, "ArtifactServer/storage")
}

func providedConsumer(h *harness) {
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
}

func assertProvidedLine(t *testing.T, h *harness, provider string) {
	t.Helper()
	removal := consumerRemoval(t)
	phases := h.service.computePhases(removal)
	if err := survivorRefusal(removal.Blocks, phases.survivors); err != nil || len(phases.outlived) == 0 {
		t.Fatalf("a provided consumer = %v, outlived %v", err, phases.outlived)
	}
	preview, err := RemovalPreview(context.Background(), h.service.capabilities, appliedConsumers(t), nil)
	if err != nil || preview.SurvivorRefusal != nil {
		t.Fatalf("the removal preview = %v (%v)", preview.SurvivorRefusal, err)
	}
	consumer, _ := preview.Plan.Block("consumer")
	through := consumer.Family
	if through == "" {
		through = consumer.Implementation
	}
	want := reconciliation.LocatedEffect{Class: reconciliation.EffectConfiguration, Location: "machine/ocp-01/root",
		Object:      through + " on Machine/ocp-01 keeps using " + provider,
		Disposition: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOutlivedService}}
	if consumer.Inverse == nil || !slices.ContainsFunc(consumer.Inverse.Effects, want.Equal) {
		t.Fatalf("the frozen consumer step = %+v, want the line %s", consumer.Inverse, want.Line())
	}
	if warnings := outlivedWarnings(preview.Plan); !slices.ContainsFunc(warnings, func(d diagnostics.Diagnostic) bool { return strings.Contains(d.Message, want.Object) }) {
		t.Fatalf("the destroy warnings = %+v", warnings)
	}
	applied, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || !slices.ContainsFunc(applied.Warnings, func(d diagnostics.Diagnostic) bool {
		return d.Code == "plan.consumer-outlives-destroy" && strings.Contains(d.Message, "freezes it as a retained line")
	}) {
		t.Fatalf("apply plan warnings = %+v (%v)", applied.Warnings, err)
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
				strings.Contains(d.Message, "on Machine/ocp-01 keeps using ArtifactServer/storage")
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
	probed, _ := user.probed.Load("storage")
	probe, _ := probed.(Probe)
	if found := probe.Consumers; len(found) != 1 || found[0].Machine != "ocp-01" || found[0].Consumer.Object != "consumer" {
		t.Fatalf("the provider's quiescence probe named %+v", found)
	}
}

// A narrowed removal, as a failed apply's rollback or a replacement over the
// remaining blocks, can keep a Machine another block realizes and this plan
// does not carry: neither installed nor claimed here, it is no provided host,
// so a service consumer on it still survives its provider and refuses.
func TestAServiceConsumerOnAMachineANarrowedRemovalNeitherInstallsNorClaimsSurvives(t *testing.T) {
	t.Parallel()
	h, user := serviceEdgeHarness(t)
	user.uses["consumer"] = []string{"ArtifactServer"}
	removal := consumerRemoval(t)
	var remaining []string
	for _, block := range removal.Blocks {
		if block.ID != "node" {
			remaining = append(remaining, block.ID)
		}
	}
	narrowed, err := removal.Retain(remaining)
	if err != nil {
		t.Fatal(err)
	}
	phases := h.service.computePhases(narrowed)
	if err := survivorRefusal(narrowed.Blocks, phases.survivors); firstCode(err) != "destroy.consumer-survives" || len(phases.outlived) != 0 {
		t.Fatalf("a consumer on a Machine the narrowed removal neither installs nor claims = %v, outlived %v", err, phases.outlived)
	}
}

// The outlived line fits an effect object however long the names it joins
// are, so a freeze never refuses its own engine-written line, and it always
// names the provider the consumer keeps using.
func TestAnOutlivedLineFitsAnEffectObjectAtMaximumNameLengths(t *testing.T) {
	t.Parallel()
	long := func(prefix string) string { return prefix + strings.Repeat("x", 63-len(prefix)) }
	for _, family := range []string{"", long("family-")} {
		consumer := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: long("consumer-"), Kind: long("Kind"), Object: long("object-"), Implementation: long("implementation-"), Family: family}}
		provider := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: long("provider-"), Kind: long("Provider"), Object: long("service-")}}
		lines := outlivedLines([]consumerEdge{{consumer: consumer, provider: provider, kept: []string{long("machine-")}, class: providedEdge}}, consumer.ID)
		if len(lines) != 1 || len(lines[0].Object) > 200 || !strings.HasSuffix(lines[0].Object, "keeps using "+provider.Kind+"/"+provider.Object) {
			t.Fatalf("the outlived line through %q = %+v", family, lines)
		}
		inverse := &reconciliation.Inverse{Effects: lines}
		step := consumer.BlockDefinition
		step.Impacts, step.Groups, step.ContentDigest, step.Request = []string{"remove it"}, []reconciliation.Group{}, strings.Repeat("a", 64), []byte(`{}`)
		step.Stage, step.Description, step.Inverse = reconciliation.StageClusters, "remove it", inverse
		if _, err := reconciliation.NewPlan(reconciliation.Destroy, []reconciliation.BlockDefinition{step}); err != nil {
			t.Fatalf("a removal holding the line %q refuses: %v", lines[0].Object, err)
		}
	}
}
