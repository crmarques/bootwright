package lifecycle

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func discoveryEntryHarness(t *testing.T) (*harness, *powerMachine) {
	h := newHarness(t)
	bindings := claimResolver{}.Bindings()
	machine := &powerMachine{testCapability: claimingCapability("machine-first-v1", "node-a"), state: Live}
	h.service.capabilities = claimResolver{bindings[0]: machine, bindings[1]: claimingCapability("machine-second-v1"), bindings[2]: claimingCapability("os-install-v1")}
	h.service.options.Preparations = []PreparationDefinition{{
		Kind: "example-inventory", Command: "machine discover", Bindings: bindings[:1],
		Bearing:  func(api.Object) (Bearing, bool) { return Bearing{}, false },
		Validate: func(context.Context, PlanInput, reconciliation.PreparationScope) error { return nil },
		Advance:  func(context.Context, PreparationAdvance) error { return nil },
	}}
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
	if err != nil || preview == nil || !slices.Equal(preview.Stops, []string{"node-a"}) {
		t.Fatalf("the discovery preview = %+v, %v", preview, diagnostics.Of(err))
	}
	mutations, files := h.workspace.mutations, maps.Clone(h.workspace.area.files)
	result, err := h.service.Prepare(ctx, request)
	if ds := diagnostics.Of(err); result != nil || len(ds) != 1 || ds[0].Code != "lifecycle.start-power" {
		t.Fatalf("a running discovery target gave %+v, %v", result, ds)
	}
	if mutations != h.workspace.mutations || !reflect.DeepEqual(files, h.workspace.area.files) || len(machine.applies) != 0 {
		t.Fatal("a refused discovery registered or ran a step")
	}
	if len(machine.readings) == 0 || machine.readings[len(machine.readings)-1].Block.Object != "node-a" {
		t.Fatalf("discovery read %+v", machine.readings)
	}
	machine.state = Quiescent
	if result, err := h.service.Prepare(ctx, request); err != nil || result == nil || result.Receipt.State != "done" {
		t.Fatalf("a stopped discovery target gave %+v, %v", result, diagnostics.Of(err))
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
	h.service.capabilities = claimResolver{bindings[0]: first, bindings[1]: second, bindings[2]: claimingCapability("os-install-v1", "node-a")}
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
	if err != nil || !slices.Equal(preview.Stops, []string{"node-a", "node-b", "node-c"}) {
		t.Fatalf("the apply preview = %+v, %v", preview, diagnostics.Of(err))
	}
	admitted()
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if got := admitted(); !slices.Equal(got, preview.Stops) {
		t.Fatalf("the apply admission read %v, its preview stops %v", got, preview.Stops)
	}
	removal, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName})
	if err != nil || !slices.Equal(removal.Stops, []string{"node-a", "node-b", "node-c"}) {
		t.Fatalf("the destroy preview = %+v, %v", removal, diagnostics.Of(err))
	}
	admitted()
	if _, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if got := admitted(); !slices.Equal(got, removal.Stops) {
		t.Fatalf("the destroy admission read %v, its preview stops %v", got, removal.Stops)
	}
}
