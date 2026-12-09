package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type implementationCapability struct {
	*testCapability
	implementation string
}

func (c implementationCapability) Plan(ctx context.Context, input PlanInput) (CapabilityPlan, error) {
	plan, err := c.testCapability.Plan(ctx, input)
	plan.Definitions = slices.DeleteFunc(slices.Clone(plan.Definitions), func(d reconciliation.BlockDefinition) bool { return d.Implementation != c.implementation })
	plan.Secrets = nil
	for _, definition := range plan.Definitions {
		refs, _ := requestRefs(definition.Request)
		plan.Secrets = append(plan.Secrets, refs...)
	}
	return plan, err
}

type implementationResolver struct{ testResolver }

func (r implementationResolver) Resolve(kind, implementation string) (Capability, bool) {
	if _, ok := r.testResolver.Resolve(kind, implementation); !ok {
		return nil, false
	}
	return implementationCapability{r.testResolver.capability.(*testCapability), implementation}, true
}

func TestAPreparationPlansOnlyThePrerequisitesItsOwnStepsDependOn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	own := CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}
	prerequisite := CapabilityBinding{Kind: "ArtifactServer", Implementation: "prerequisite-v1"}
	needed, unrelated := stagedDefinition("needed", reconciliation.StageInfrastructureServices), stagedDefinition("unrelated", reconciliation.StageInfrastructureServices)
	needed.Implementation, unrelated.Implementation = prerequisite.Implementation, prerequisite.Implementation
	unrelated.Request = json.RawMessage(`{"authRef":"unrelated-key","name":"unrelated"}`)
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{needed, unrelated, stagedDefinition("inventory", reconciliation.StageInfrastructureServices, "needed")})
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = implementationResolver{testResolver{capability: h.capability, bindings: []CapabilityBinding{own, prerequisite}}}
		c.Options.Preparations = []PreparationDefinition{{
			Kind: "example-inventory", Command: "machine discover", Bindings: []CapabilityBinding{own},
			Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
			Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
			Advance:  func(context.Context, PreparationAdvance) error { return nil },
		}}
	})
	request := requestPreparation()
	request.PreparePrerequisites = true
	if _, err := h.service.Prepare(ctx, request); err != nil {
		t.Fatalf("%v: %+v", err, diagnostics.Of(err))
	}
	if !slices.Equal(h.capability.applies, []string{"needed", "inventory"}) || slices.Contains(h.binder.bound, "unrelated-key") {
		t.Fatalf("the preparation ran %v and bound %v", h.capability.applies, h.binder.bound)
	}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("%v: %+v", err, diagnostics.Of(err))
	}
	if !slices.Equal(h.capability.applies, []string{"needed", "inventory", "unrelated"}) {
		t.Fatalf("the apply after the preparation ran %v", h.capability.applies)
	}
	h.capability.applies = nil
	again, err := h.service.Prepare(ctx, request)
	if err != nil || again == nil || len(h.capability.applies) != 0 || len(h.capability.destroys) != 0 {
		t.Fatalf("a preparation over owned prerequisites returned %+v, %v, ran %v and removed %v", again, diagnostics.Of(err), h.capability.applies, h.capability.destroys)
	}
}

// A preparation whose closure reaches an operating-system installation or a
// block that consumes data refuses before any operation is registered,
// naming the target's block that waits for it and the exit; the same closure
// without that block prepares.
func TestAPreparationClosureHoldingAnInstallOrDataLossRefusesBeforeRegistration(t *testing.T) {
	t.Parallel()
	for name, mark := range map[string]func(*reconciliation.BlockDefinition, *CapabilityBinding){
		"installation": func(_ *reconciliation.BlockDefinition, bound *CapabilityBinding) {
			bound.Family = machine.InstallFamily
		},
		"data loss": func(needed *reconciliation.BlockDefinition, _ *CapabilityBinding) {
			needed.Consumes = []string{"data-loss"}
		},
		"neither": func(*reconciliation.BlockDefinition, *CapabilityBinding) {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			own := CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}
			host := CapabilityBinding{Kind: "ArtifactServer", Implementation: "host-v1"}
			needed := stagedDefinition("host", reconciliation.StageMachines)
			needed.Implementation = host.Implementation
			mark(&needed, &host)
			h := newPlannedHarness(t, []reconciliation.BlockDefinition{needed, stagedDefinition("inventory", reconciliation.StageMachines, "host")})
			resolved := implementationResolver{testResolver{capability: h.capability, bindings: []CapabilityBinding{own, {Kind: host.Kind, Implementation: host.Implementation}}}}
			h.reconfigure(func(c *TestConfig) {
				c.Capabilities = familyBindings{CapabilityResolver: resolved, bindings: []CapabilityBinding{own, host}}
				c.Options.Preparations = []PreparationDefinition{{
					Kind: "example-inventory", Command: "machine discover", Bindings: []CapabilityBinding{own},
					Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
					Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
					Advance:  func(context.Context, PreparationAdvance) error { return nil },
				}}
			})
			request := requestPreparation()
			request.PreparePrerequisites = true
			_, err := h.service.Prepare(ctx, request)
			index, indexErr := operationstore.New(h.workspace.area, h.workspace.logArea, func() time.Time { return time.Unix(0, 0) }).Index(ctx)
			if indexErr != nil {
				t.Fatal(indexErr)
			}
			if name == "neither" {
				if err != nil || index.Current == "" || !slices.Equal(h.capability.applies, []string{"host", "inventory"}) {
					t.Fatalf("the preparation returned %+v, registered %q and ran %v", diagnostics.Of(err), index.Current, h.capability.applies)
				}
				return
			}
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != prepareRefused.Code || index.Current != "" || len(h.capability.applies) != 0 {
				t.Fatalf("the preparation refused %+v, registered %q and ran %v", reported, index.Current, h.capability.applies)
			}
			if !strings.Contains(reported[0].Message, "needs block inventory of ArtifactServer/inventory, which waits for block host") ||
				!strings.Contains(reported[0].Remediation, "place ArtifactServer/inventory on the controller Machine") {
				t.Fatalf("the refusal names %q and the exit %q", reported[0].Message, reported[0].Remediation)
			}
		})
	}
}

type familyBindings struct {
	CapabilityResolver
	bindings []CapabilityBinding
}

func (familyBindings) Agree() error { return nil }

func (r familyBindings) Bindings() []CapabilityBinding { return slices.Clone(r.bindings) }

// A preparation after an apply whose lineage owns an installation keeps that
// owned step beside its own and prepares: only a step the preparation would
// add refuses.
func TestAPreparationBesideAnOwnedInstallationPrepares(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	own := CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}
	host := CapabilityBinding{Kind: "ArtifactServer", Implementation: "host-v1", Family: machine.InstallFamily}
	installed := stagedDefinition("host", reconciliation.StageMachines)
	installed.Implementation = host.Implementation
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{installed, stagedDefinition("inventory", reconciliation.StageMachines)})
	resolved := implementationResolver{testResolver{capability: h.capability, bindings: []CapabilityBinding{own, {Kind: host.Kind, Implementation: host.Implementation}}}}
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = familyBindings{CapabilityResolver: resolved, bindings: []CapabilityBinding{own, host}}
		c.Options.Preparations = []PreparationDefinition{{
			Kind: "example-inventory", Command: "machine discover", Bindings: []CapabilityBinding{own},
			Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
			Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
			Advance:  func(context.Context, PreparationAdvance) error { return nil },
		}}
	})
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("%v: %+v", err, diagnostics.Of(err))
	}
	h.capability.applies = nil
	request := requestPreparation()
	request.PreparePrerequisites = true
	if _, err := h.service.Prepare(ctx, request); err != nil || len(h.capability.applies) != 0 {
		t.Fatalf("the preparation beside an owned installation returned %+v and ran %v", diagnostics.Of(err), h.capability.applies)
	}
}

// A target's own block that consumes data is a capability defect, so no root
// of the closure installs or consumes data unless the lineage owns it.
func TestAPreparationTargetConsumingDataIsADefect(t *testing.T) {
	t.Parallel()
	own := CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}
	inventory := stagedDefinition("inventory", reconciliation.StageMachines)
	inventory.Consumes = []string{"data-loss"}
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{inventory})
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = implementationResolver{testResolver{capability: h.capability, bindings: []CapabilityBinding{own}}}
		c.Options.Preparations = []PreparationDefinition{{
			Kind: "example-inventory", Command: "machine discover", Bindings: []CapabilityBinding{own},
			Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
			Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
			Advance:  func(context.Context, PreparationAdvance) error { return nil },
		}}
	})
	request := requestPreparation()
	request.PreparePrerequisites = true
	_, err := h.service.Prepare(context.Background(), request)
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != planCapabilityDefect.Code || len(h.capability.applies) != 0 {
		t.Fatalf("a consuming target returned %+v and ran %v", reported, h.capability.applies)
	}
}

// An owned step is kept and never refused, but a new installation it now
// waits for is: the refusal names the owned step, and the exit, the step no
// longer waiting for the installation, prepares.
func TestAPreparationRefusesANewInstallationAnOwnedStepWaitsFor(t *testing.T) {
	t.Parallel()
	for _, owner := range []string{"plain", "install"} {
		t.Run(owner, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			own := CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}
			host := CapabilityBinding{Kind: "ArtifactServer", Implementation: "host-v1", Family: machine.InstallFamily}
			plain := CapabilityBinding{Kind: "ArtifactServer", Implementation: "plain-v1"}
			service := stagedDefinition("service", reconciliation.StageMachines)
			service.Implementation = plain.Implementation
			if owner == "install" {
				service.Implementation = host.Implementation
			}
			h := newPlannedHarness(t, []reconciliation.BlockDefinition{service, stagedDefinition("inventory", reconciliation.StageMachines)})
			resolved := implementationResolver{testResolver{capability: h.capability, bindings: []CapabilityBinding{own, {Kind: host.Kind, Implementation: host.Implementation}, plain}}}
			h.reconfigure(func(c *TestConfig) {
				c.Capabilities = familyBindings{CapabilityResolver: resolved, bindings: []CapabilityBinding{own, host, plain}}
				c.Options.Preparations = []PreparationDefinition{{
					Kind: "example-inventory", Command: "machine discover", Bindings: []CapabilityBinding{own},
					Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
					Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
					Advance:  func(context.Context, PreparationAdvance) error { return nil },
				}}
			})
			if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
				t.Fatalf("%v: %+v", err, diagnostics.Of(err))
			}
			added := stagedDefinition("added", reconciliation.StageMachines)
			added.Implementation = host.Implementation
			waiting := service
			waiting.Dependencies = []string{"added"}
			h.capability.definitions = []reconciliation.BlockDefinition{added, waiting, stagedDefinition("inventory", reconciliation.StageMachines)}
			h.capability.applies = nil
			request := requestPreparation()
			request.PreparePrerequisites = true
			_, err := h.service.Prepare(ctx, request)
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != prepareRefused.Code || len(h.capability.applies) != 0 ||
				!strings.Contains(reported[0].Message, "needs block service of ArtifactServer/service, which waits for block added") {
				t.Fatalf("a new installation an owned step waits for returned %+v and ran %v", reported, h.capability.applies)
			}
			h.capability.definitions = []reconciliation.BlockDefinition{added, service, stagedDefinition("inventory", reconciliation.StageMachines)}
			if _, err := h.service.Prepare(ctx, request); err != nil || len(h.capability.applies) != 0 {
				t.Fatalf("the exit, the owned step not waiting for the installation, returned %+v and ran %v", diagnostics.Of(err), h.capability.applies)
			}
		})
	}
}

// A facet need waits on whichever binding of its kind provides the facet, so
// an unplanned binding of that kind answers it; a family need answers only
// to its own family's binding.
func TestAnUnplannedBindingAnswersAFacetNeedOfItsKind(t *testing.T) {
	t.Parallel()
	bindings := []CapabilityBinding{{Kind: "CephCluster", Implementation: "core-v1", Family: "storage-core"}, {Kind: "CephCluster", Implementation: "image-v1", Family: "storage-image"}}
	unplanned := []unplannedBinding{{bound: bindings[0]}}
	for need, answers := range map[reconciliation.ObjectRef]bool{
		{Kind: "CephCluster", Object: "c", Family: "ceph-root"}:               true,
		{Kind: "CephCluster", Object: "c", Family: "storage-core"}:            true,
		{Kind: "CephCluster", Object: "c", Family: reconciliation.EveryBlock}: true,
		{Kind: "CephCluster", Object: "c", Family: "storage-image"}:           false,
		{Kind: "CephConsumer", Object: "c", Family: "ceph-root"}:              false,
	} {
		if got := unplannedFor(unplanned, need, bindings) != nil; got != answers {
			t.Errorf("%+v answered = %t", need, got)
		}
	}
}
