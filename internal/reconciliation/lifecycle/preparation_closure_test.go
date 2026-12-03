package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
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
	h.service.capabilities = implementationResolver{testResolver{capability: h.capability, bindings: []CapabilityBinding{own, prerequisite}}}
	h.service.options.Preparations = []PreparationDefinition{{
		Kind: "example-inventory", Command: "machine discover", Bindings: []CapabilityBinding{own}, Prerequisites: []CapabilityBinding{prerequisite},
		Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
		Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
		Advance:  func(context.Context, PreparationAdvance) error { return nil },
	}}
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
