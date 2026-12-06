package lifecycle

import (
	"context"
	"slices"
	"sync"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type pendingFleet struct{ preparedFleet }

func (c pendingFleet) Plan(ctx context.Context, input PlanInput) (CapabilityPlan, error) {
	p, err := c.preparedFleet.Plan(ctx, input)
	pending := func(d reconciliation.BlockDefinition) bool { return slices.Contains(input.Pendable, d.Object) }
	for _, definition := range p.Definitions {
		if pending(definition) {
			p.Pending = append(p.Pending, definition)
		}
	}
	p.Definitions = slices.DeleteFunc(slices.Clone(p.Definitions), pending)
	return p, err
}

type pendingInstall struct{ *testCapability }

func (c pendingInstall) Plan(ctx context.Context, input PlanInput) (CapabilityPlan, error) {
	p, err := c.testCapability.Plan(ctx, input)
	pending := func(d reconciliation.BlockDefinition) bool { return slices.Contains(input.Pendable, d.Object) }
	for _, definition := range p.Definitions {
		if pending(definition) {
			p.Pending = append(p.Pending, definition)
		}
	}
	p.Definitions = slices.DeleteFunc(slices.Clone(p.Definitions), pending)
	return p, err
}

// An automatic preparation proves off only the Machines its following
// installation can realize: never a pendable Machine outside a scoped
// selection, and never a Machine whose realizing step the lineage already
// started, so a plain apply after a scoped install does not read the running
// nodes it owns.
func TestAnAutomaticPreparationReadsOnlyTheMachinesItsInstallationCanRealize(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	fleet := &fleetPower{testCapability: claimingCapability("machine-first-v1", "node-a", "node-c"), live: map[string]bool{"node-c": true}}
	var lock sync.Mutex
	missing := []string{"node-a", "node-c"}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = claimResolver{bindings[0]: pendingFleet{preparedFleet{fleet}}, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: pendingInstall{claimingCapability("os-install-v1", "node-a", "node-c")}}
		c.Options.Preparations = []PreparationDefinition{{
			Kind: "example-inventory", Command: "machine discover", Bindings: bindings[:1],
			Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
			Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
			Advance:  func(context.Context, PreparationAdvance) error { return nil },
			Automatic: func(context.Context, PlanInput, reconciliation.Selection) ([]string, error) {
				lock.Lock()
				defer lock.Unlock()
				return slices.Clone(missing), nil
			},
		}}
	})
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, Machines: []string{"node-a"}, SkipConfirmation: true}); err != nil || slices.Contains(fleet.readings, "node-c") {
		t.Fatalf("the scoped apply read %v: %v", fleet.readings, diagnostics.Of(err))
	}
	lock.Lock()
	missing = []string{"node-c"}
	lock.Unlock()
	fleet.live, fleet.readings = map[string]bool{"node-a": true}, nil
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil || !slices.Equal(slices.Compact(slices.Sorted(slices.Values(fleet.readings))), []string{"node-c"}) {
		t.Fatalf("the plain apply after it read %v: %v", fleet.readings, diagnostics.Of(err))
	}
	_, p2 := headPlan(t, h)
	t.Logf("then read %v and froze %v", fleet.readings, planIDs(p2))
}

// When every Machine an automatic preparation cannot prove off is one of its
// targets, the refusal names the scoped apply of every cluster none of them
// is a node of; otherwise it names none.
func TestAnUnreadablePreparationTargetNamesTheScopedInstall(t *testing.T) {
	t.Parallel()
	decided := operationPlan{verb: reconciliation.Apply, fresh: true, plan: reconciliation.Plan{Verb: reconciliation.Apply,
		Preparation: &reconciliation.PreparationScope{Kind: "example-inventory", Command: string(reconciliation.Apply), Targets: []string{"ceph-1", "ceph-2"}}}}
	clusters := map[string][]string{"ceph-1": {"ceph"}, "ceph-2": {"ceph"}, "node-e": {"east"}, "node-w": {"west"}}
	want := "install what does not wait for Machine/ceph-1 now with bootwright apply --context lab --clusters east,west"
	if got := scopedInstall(testContextName, decided, []string{"ceph-1"}, clusters); got != want {
		t.Fatalf("the scoped install remedy reads %q", got)
	}
	if got := scopedInstall(testContextName, decided, []string{"ceph-1", "node-e"}, clusters); got != "" {
		t.Fatalf("a blocked Machine outside the preparation names %q", got)
	}
	decided.plan.Preparation.Command = "machine discover"
	if got := scopedInstall(testContextName, decided, []string{"ceph-1"}, clusters); got != "" {
		t.Fatalf("an explicit preparation names %q", got)
	}
}

type installAfterFleet struct {
	*testCapability
	cut bool
}

func (c installAfterFleet) Plan(ctx context.Context, input PlanInput) (CapabilityPlan, error) {
	p, err := c.testCapability.Plan(ctx, input)
	p.Definitions = slices.Clone(p.Definitions)
	for index, definition := range p.Definitions {
		if c.cut && definition.Object == "node-c" {
			p.Definitions[index].Dependencies = append(slices.Clone(definition.Dependencies), "machine-first-v1-node-a")
		}
	}
	return p, err
}

// After a scoped apply that installed only node-c, the automatic preparation
// of node-a never reads the running node-c the lineage owns, unless the
// following installation adds a step over node-c that the scoped apply cut.
func TestAnAutomaticPreparationReadsAnOwnedMachineOnlyWhenItsInstallationStepsOverIt(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		cut  bool
		want []string
	}{
		"installed": {want: []string{"node-a"}},
		"cut":       {cut: true, want: []string{"node-a", "node-c"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			h := newHarness(t)
			bindings := claimResolver{}.Bindings()
			fleet := &fleetPower{testCapability: claimingCapability("machine-first-v1", "node-a", "node-c"), live: map[string]bool{}}
			h.reconfigure(func(c *TestConfig) {
				c.Capabilities = claimResolver{bindings[0]: pendingFleet{preparedFleet{fleet}}, bindings[1]: claimingMachine("machine-second-v1"), bindings[2]: installAfterFleet{claimingCapability("os-install-v1", "node-a", "node-c"), test.cut}}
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
			if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, Machines: []string{"node-c"}, SkipConfirmation: true}); err != nil {
				t.Fatalf("the scoped apply: %v", diagnostics.Of(err))
			}
			fleet.live, fleet.readings = map[string]bool{"node-c": !test.cut}, nil
			if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil || !slices.Equal(slices.Compact(slices.Sorted(slices.Values(fleet.readings))), test.want) {
				t.Fatalf("the plain apply after it read %v, want %v: %v", fleet.readings, test.want, diagnostics.Of(err))
			}
		})
	}
}
