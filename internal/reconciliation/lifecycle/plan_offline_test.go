package lifecycle

import (
	"context"
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// PlanOffline runs the engine's unscoped unsupported check before it plans, so
// a capability's planted Unsupported report refuses it exactly as it refuses
// the Service's preview; without the report it plans.
func TestAPlantedUnsupportedReportRefusesTheServiceAndPlanOfflineAlike(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	state, err := compileWith(context.Background(), h.service.compiler, desiredstate.Sources{})
	if err != nil {
		t.Fatal(err)
	}
	offline := func() error {
		_, err := PlanOffline(context.Background(), h.service.capabilities, h.service.options, ContextIdentity{Name: "lab"}, state, nil)
		return err
	}
	if err := offline(); err != nil {
		t.Fatalf("PlanOffline refuses an unrefused state: %v", diagnostics.Of(err))
	}
	h.capability.unsupported = []Refusal{{Kind: "Machine", Name: "guest", Reason: "the planted report refuses it"}}
	_, served := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	planned := offline()
	if len(diagnostics.Of(served)) == 0 || diagnostics.Of(served)[0].Code != "plan.object-unsupported" {
		t.Fatalf("the Service previews %v", diagnostics.Of(served))
	}
	if !reflect.DeepEqual(diagnostics.Of(planned), diagnostics.Of(served)) {
		t.Fatalf("PlanOffline refuses %+v, the Service %+v", diagnostics.Of(planned), diagnostics.Of(served))
	}
}
