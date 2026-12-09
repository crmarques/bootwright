package lifecycle

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func admittedConsumes(definition reconciliation.BlockDefinition) ([]string, error) {
	catalog := api.NewCatalog([]api.Object{api.NewObject(api.Machine, "node-a", api.MapValue(), api.MapValue())})
	admitted, err := admitDefinitions(nil, compilation.NewState(catalog, catalog, nil), CapabilityBinding{Kind: string(api.Machine), Implementation: "machine-v1"},
		[]reconciliation.BlockDefinition{definition}, false, clusterMachineOwners(catalog), map[string]bool{}, false)
	if err != nil {
		return nil, err
	}
	return admitted[0].Consumes, nil
}

func TestACapabilitySettingDataLossByHandIsADefect(t *testing.T) {
	t.Parallel()
	machine := reconciliation.BlockDefinition{ID: "machine-node-a", Kind: string(api.Machine), Object: "node-a", Stage: reconciliation.StageMachines}
	byHand := machine
	byHand.Consumes = []string{reconciliation.AuthorizationDataLoss}
	if _, err := admittedConsumes(byHand); len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != planCapabilityDefect.Code {
		t.Fatalf("a hand-set data-loss was admitted: %+v", diagnostics.Of(err))
	}
	declared := machine
	declared.Applies = []reconciliation.LocatedEffect{reconciliation.InstalledOver("node-a")}
	if consumes, err := admittedConsumes(declared); err != nil || !slices.Equal(consumes, []string{reconciliation.AuthorizationDataLoss}) {
		t.Fatalf("an apply overwriting a root consumes %v (%v)", consumes, err)
	}
	if consumes, err := admittedConsumes(machine); err != nil || consumes == nil || len(consumes) != 0 {
		t.Fatalf("an apply declaring nothing consumes %v (%v)", consumes, err)
	}
	retained := machine
	retained.Applies = []reconciliation.LocatedEffect{reconciliation.RetainedEffect(reconciliation.EffectData, reconciliation.RootOf("node-a"), "x", reconciliation.RetainedOutlivesContext)}
	if _, err := admittedConsumes(retained); len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != planCapabilityDefect.Code {
		t.Fatalf("an apply effect it does not perform was admitted: %+v", diagnostics.Of(err))
	}
}
