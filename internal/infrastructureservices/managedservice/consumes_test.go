package managedservice

import (
	"context"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func removalConsumes(t *testing.T, definition Definition) []string {
	t.Helper()
	catalog := catalogOf(controller(), service(api.Proxy, "lab-proxy"))
	capability := NewCapability(definition, nil)
	plan, err := capability.Plan(context.Background(), lifecycle.PlanInput{
		Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: testContext, OwnershipID: testOwner},
		State: compilation.NewState(catalog, catalog, nil), Controller: "controller",
	})
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan = %+v (%v)", plan, err)
	}
	removal, err := capability.Removal(context.Background(), reconciliation.Block{BlockDefinition: plan.Definitions[0]})
	if err != nil {
		t.Fatal(err)
	}
	return reconciliation.ConsumedBy(removal.Effects)
}

// A network service's content root is configuration its frozen input
// rebuilds, so its removal consumes nothing; a kind whose content root holds
// what clients stored there removes data and asks data-loss.
func TestAManagedServiceRemovalConsumesWhatItsContentRootHolds(t *testing.T) {
	t.Parallel()
	if consumed := removalConsumes(t, testDefinition()); len(consumed) != 0 {
		t.Fatalf("a proxy's removal consumes %v; its content root holds no data", consumed)
	}
	storing := testDefinition()
	storing.ContentClass = reconciliation.EffectData
	if consumed := removalConsumes(t, storing); !slices.Equal(consumed, []string{reconciliation.AuthorizationDataLoss}) {
		t.Fatalf("a storing service's removal consumes %v, want data-loss", consumed)
	}
}
