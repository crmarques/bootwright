package lifecycle

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func discoveryEntryHarness(t *testing.T) (*harness, *powerMachine) {
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	machine := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Live}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: machine, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
		c.Options.Preparations = []PreparationDefinition{{
			Kind: "example-inventory", Command: "machine discover", Bindings: bindings[:1],
			Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
			Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
			Advance:  func(context.Context, PreparationAdvance) error { return nil },
		}}
	})
	return h, machine
}

// B1623: explicit machine discover proves its named Machines off before it
// registers, as apply does, and its preview names them under Stop before
// running.
func TestExplicitDiscoveryRefusesARunningTargetBeforeRegistration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, machine := discoveryEntryHarness(t)
	request := PrepareRequest{ContextName: testContextName, Kind: "example-inventory", Targets: []string{"node-a"}, SkipConfirmation: true}
	preview, err := h.service.PlanPreparation(ctx, request)
	if err != nil || preview == nil || !slices.Equal(preview.PowerOff, []string{"node-a"}) {
		t.Fatalf("the discovery preview = %+v, %v", preview, diagnostics.Of(err))
	}
	mutations, files := h.workspace.mutations, maps.Clone(h.workspace.area.files)
	result, err := h.service.Prepare(ctx, request)
	ds := diagnostics.Of(err)
	if result != nil || len(ds) != 1 || ds[0].Code != "lifecycle.start-power" {
		t.Fatalf("a running discovery target gave %+v, %v", result, ds)
	}
	if exit := "repeat bootwright machine discover --context lab --name node-a"; !strings.Contains(ds[0].Remediation, exit) || strings.Contains(ds[0].Remediation, "bootwright apply") {
		t.Fatalf("the refusal names %q, not %q", ds[0].Remediation, exit)
	}
	if mutations != h.workspace.mutations || !reflect.DeepEqual(files, h.workspace.area.files) || len(machine.applies) != 0 {
		t.Fatal("a refused discovery registered or ran a step")
	}
	if len(machine.readings) == 0 || machine.readings[len(machine.readings)-1].Block.Object != "node-a" {
		t.Fatalf("discovery read %+v", machine.readings)
	}
	machine.state = Quiescent
	if result, err := h.service.Prepare(ctx, request); err != nil || result == nil || result.Receipt.State != "done" {
		t.Fatalf("the named exit, a stopped discovery target, gave %+v, %v", result, diagnostics.Of(err))
	}
}

// B1624: the preview names exactly the set admission reads, which the
// decision computes once, for a fresh apply and a fresh destroy.
func TestThePreviewStopsTheEntrySetAdmissionReads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	first := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a", "node-b"), state: Quiescent}
	second := &powerMachine{testCapability: claimingCapability("machine-second-v1", "node-c"), state: Quiescent}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: first, bindings[1]: second, bindings[2]: claimingCapability("os-install-v1", "node-a")}
	})
	admitted := func() []string {
		var names []string
		for _, machine := range []*powerMachine{first, second} {
			for _, probe := range machine.readings {
				names = append(names, probe.Block.Object)
			}
			machine.readings = nil
		}
		return slices.Compact(slices.Sorted(slices.Values(names)))
	}
	preview, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || !slices.Equal(preview.PowerOff, []string{"node-a", "node-b", "node-c"}) {
		t.Fatalf("the apply preview = %+v, %v", preview, diagnostics.Of(err))
	}
	admitted()
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if got := admitted(); !slices.Equal(got, preview.PowerOff) {
		t.Fatalf("the apply admission read %v, its preview stops %v", got, preview.PowerOff)
	}
	removal, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName})
	if err != nil || !slices.Equal(removal.PowerOff, []string{"node-a", "node-b", "node-c"}) {
		t.Fatalf("the destroy preview = %+v, %v", removal, diagnostics.Of(err))
	}
	admitted()
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if got := admitted(); !slices.Equal(got, removal.PowerOff) {
		t.Fatalf("the destroy admission read %v, its preview stops %v", got, removal.PowerOff)
	}
}

type fleetPower struct {
	*testCapability
	live     map[string]bool
	readings []string
}

func (m *fleetPower) StartPowerSecrets(reconciliation.Block) ([]string, error) { return nil, nil }

func (m *fleetPower) StartPower(_ context.Context, probe Probe) (Quiescence, error) {
	m.readings = append(m.readings, probe.Block.Object)
	if m.live[probe.Block.Object] {
		return Quiescence{State: Live, Reason: "native state"}, nil
	}
	return Quiescence{State: Quiescent, Reason: "native state"}, nil
}

// An explicit preparation proves off only the Machines it names: a running
// Machine an earlier apply owns, which the preparation's plan retains, blocks
// neither machine discover of a stopped new Machine nor machine enroll.
func TestAnOwnedRunningMachineBlocksNoExplicitPreparation(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"machine discover", "machine enroll"} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			h := newHarness(t)
			bindings := claimResolver{}.Bindings()
			machine := &fleetPower{testCapability: claimingCapability("machine-first-v1", "node-c"), live: map[string]bool{}}
			provided := claimingCapability("os-install-v1")
			h.reconfigure(func(c *TestConfig) {
				c.Capabilities = claimResolver{bindings[0]: machine, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: provided}
			})
			if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			machine.live["node-c"], machine.readings = true, nil
			target, prepared := "node-a", bindings[:1]
			machine.definitions = claimingCapability("machine-first-v1", target).definitions
			if command == "machine enroll" {
				target, prepared = "node-p", bindings[2:]
				machine.definitions = nil
				provided.definitions = claimingCapability("os-install-v1", target).definitions
			}
			h.reconfigure(func(c *TestConfig) {
				c.Options.Preparations = []PreparationDefinition{{
					Kind: "example-inventory", Command: command, Bindings: prepared,
					Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
					Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
					Advance:  func(context.Context, PreparationAdvance) error { return nil },
				}}
			})
			request := PrepareRequest{ContextName: testContextName, Kind: "example-inventory", Targets: []string{target}, SkipConfirmation: true}
			result, err := h.service.Prepare(ctx, request)
			if err != nil || result == nil || slices.Contains(machine.readings, "node-c") {
				t.Fatalf("%s of %s beside the running owned node-c gave %+v, %v (read %v)", command, target, result, diagnostics.Of(err), machine.readings)
			}
		})
	}
}

type preparedFleet struct{ *fleetPower }

func (c preparedFleet) Plan(ctx context.Context, input PlanInput) (CapabilityPlan, error) {
	p, err := c.testCapability.Plan(ctx, input)
	if input.Preparation != nil {
		p.Definitions = slices.DeleteFunc(slices.Clone(p.Definitions), func(d reconciliation.BlockDefinition) bool {
			return !slices.Contains(input.Preparation.Targets, d.Object)
		})
	}
	return p, err
}

// B1624: an automatic preparation's frozen plan selects fewer Machines than
// the fleet its admission reads; the preview stops that whole fleet.
func TestAnAutomaticPreparationPreviewStopsTheFleetItsAdmissionReads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	fleet := &fleetPower{testCapability: claimingCapability("machine-first-v1", "node-a", "node-b"), live: map[string]bool{}}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: preparedFleet{fleet}, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
		c.Options.Preparations = []PreparationDefinition{{
			Kind: "example-inventory", Command: "machine discover", Bindings: bindings[:1],
			Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
			Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
			Advance:  func(context.Context, PreparationAdvance) error { return nil },
			Automatic: func(context.Context, PlanInput, reconciliation.Selection) ([]string, error) {
				return []string{"node-a"}, nil
			},
		}}
	})
	preview, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || preview == nil {
		t.Fatalf("the automatic preparation preview = %+v, %v", preview, diagnostics.Of(err))
	}
	if steps := len(preview.Steps); steps != 1 {
		t.Fatalf("the frozen preparation plan holds %d steps, want node-a's alone", steps)
	}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	read := slices.Compact(slices.Sorted(slices.Values(fleet.readings)))
	if !slices.Equal(read, []string{"node-a", "node-b"}) || !slices.Equal(preview.PowerOff, read) {
		t.Fatalf("admission read %v, its preview stops %v", read, preview.PowerOff)
	}
}

type containingResolver struct {
	claimResolver
	cluster Capability
}

func (containingResolver) Agree() error { return nil }

func (r containingResolver) Bindings() []CapabilityBinding {
	return append(r.claimResolver.Bindings(), CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"})
}

func (r containingResolver) Resolve(kind, implementation string) (Capability, bool) {
	if kind == "ArtifactServer" {
		return r.cluster, true
	}
	return r.claimResolver.Resolve(kind, implementation)
}

type nodeCluster struct {
	*testCapability
	nodes []string
}

func (c nodeCluster) nodeMachines(reconciliation.Block) ([]string, error) { return c.nodes, nil }

type hostedPower struct{ *fleetPower }

func (hostedPower) PowerContainer(reconciliation.Block) (reconciliation.ObjectRef, error) {
	return reconciliation.ObjectRef{Kind: "ArtifactServer", Object: "host-cluster"}, nil
}

type preparedHosted struct{ hostedPower }

func (c preparedHosted) Plan(ctx context.Context, input PlanInput) (CapabilityPlan, error) {
	return preparedFleet{c.fleetPower}.Plan(ctx, input)
}

// B1622: a fresh apply whose automatic preparation freezes only the Machine it
// discovers still settles a contained Machine by its host cluster's nodes,
// which only the full plan names: a running node refuses by name, and the
// named exit, stopping it and repeating the apply, is admitted.
func TestAnAutomaticPreparationSettlesAContainedMachineByTheFullPlan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	hosts := &fleetPower{testCapability: claimingCapability("machine-first-v1", "node-h1", "node-h2"), live: map[string]bool{"node-h2": true}}
	hosted := preparedHosted{hostedPower{&fleetPower{testCapability: claimingCapability("machine-second-v1", "node-v"), live: map[string]bool{}}}}
	cluster := nodeCluster{testCapability: &testCapability{definitions: []reconciliation.BlockDefinition{definition("host-cluster")}}, nodes: []string{"node-h1", "node-h2"}}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = containingResolver{claimResolver{bindings[0]: preparedFleet{hosts}, bindings[1]: hosted, bindings[2]: claimingCapability("os-install-v1")}, cluster}
		c.Options.Preparations = []PreparationDefinition{{
			Kind: "example-inventory", Command: "machine discover", Bindings: bindings[:1],
			Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
			Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
			Advance:  func(context.Context, PreparationAdvance) error { return nil },
			Automatic: func(context.Context, PlanInput, reconciliation.Selection) ([]string, error) {
				return []string{"node-h1"}, nil
			},
		}}
	})
	apply := ApplyRequest{ContextName: testContextName, SkipConfirmation: true}
	_, err := h.service.Apply(ctx, apply)
	if ds := diagnostics.Of(err); len(ds) != 1 || ds[0].Code != "lifecycle.start-power" || !strings.Contains(ds[0].Message, "Machine/node-v (its host cluster's node Machine/node-h2 was not proved off in this check)") ||
		!strings.Contains(ds[0].Remediation, "repeat bootwright apply --context lab") {
		t.Fatalf("a running host node gave %v", ds)
	}
	hosts.live["node-h2"] = false
	if _, err := h.service.Apply(ctx, apply); err != nil {
		t.Fatalf("the named exit: %v", diagnostics.Of(err))
	}
	if len(hosted.readings) != 0 {
		t.Fatalf("entry read the contained Machine itself: %v", hosted.readings)
	}
}

// B1622: a contained Machine is settled off at entry, with no reading of its
// own, only when every node Machine of its host cluster reads off in the same
// round; one that reads on, or one this round does not read, refuses it.
func TestAContainedMachineIsOffOnlyWhenEveryHostNodeReadsOff(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	hosts := &fleetPower{testCapability: claimingCapability("machine-first-v1", "node-h1", "node-h2"), live: map[string]bool{}}
	hosted := hostedPower{&fleetPower{testCapability: claimingCapability("machine-second-v1", "node-v"), live: map[string]bool{"node-v": true}}}
	cluster := nodeCluster{testCapability: &testCapability{definitions: []reconciliation.BlockDefinition{definition("host-cluster")}}, nodes: []string{"node-h1", "node-h2", "node-x"}}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = containingResolver{claimResolver{bindings[0]: hosts, bindings[1]: hosted, bindings[2]: claimingCapability("os-install-v1")}, cluster}
	})
	apply := ApplyRequest{ContextName: testContextName, SkipConfirmation: true}
	refused := func(want string) {
		t.Helper()
		_, err := h.service.Apply(ctx, apply)
		if ds := diagnostics.Of(err); len(ds) != 1 || ds[0].Code != "lifecycle.start-power" || !strings.Contains(ds[0].Message, want) {
			t.Fatalf("the contained Machine gave %v, want %q", ds, want)
		}
	}
	refused("Machine/node-v (its host cluster's node Machine/node-x is not a managed Machine of this context, so nothing proves it off)")
	if _, err := h.service.Apply(ctx, apply); !strings.Contains(diagnostics.Of(err)[0].Remediation, "declare Machine/node-x as a managed Machine of this context, or correct the nodes of ArtifactServer/host-cluster") {
		t.Fatalf("the refusal over an undeclared node names no exit: %v", diagnostics.Of(err))
	}
	cluster.nodes = cluster.nodes[:2]
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = containingResolver{claimResolver{bindings[0]: hosts, bindings[1]: hosted, bindings[2]: claimingCapability("os-install-v1")}, cluster}
	})
	hosts.live["node-h2"] = true
	refused("Machine/node-v (its host cluster's node Machine/node-h2 was not proved off in this check)")
	hosts.live["node-h2"] = false
	if _, err := h.service.Apply(ctx, apply); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(hosted.readings) != 0 {
		t.Fatalf("entry read the contained Machine itself: %v", hosted.readings)
	}
}

func (c nodeCluster) Facts(block reconciliation.Block) (Facts, error) { return doubleFacts(c, block) }

func (m fleetPower) Facts(block reconciliation.Block) (Facts, error) {
	return realizedFacts(m.testCapability.Facts(block))
}

// The fleet an automatic preparation's entry proof plans refuses a listed
// binding this executable cannot resolve, rather than leaving its Machines
// out of the proof.
func TestTheFleetRefusesABindingItCannotResolve(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: claimingMachine("machine-first-v1"), bindings[2]: claimingCapability("os-install-v1")}
	})
	_, err := h.service.fleetBlocks(context.Background(), h.workspace.view(), func(CapabilityBinding, Capability) bool { return true })
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != planCapabilityMissing.Code {
		t.Fatalf("the fleet = %v, want %s", reported, planCapabilityMissing.Code)
	}
}
