package lifecycle

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func remainsHarness(t *testing.T) *harness {
	t.Helper()
	h := newPlannedHarness(t, chainedDefinitions())
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: retainingCapability{h.capability}} })
	completeApply(t, h)
	return h
}

func lastRemains(t *testing.T, h *harness) reconciliation.Remains {
	t.Helper()
	var remains reconciliation.Remains
	err := h.workspace.ReadLifecycle(context.Background(), testContextName, func(view View) error {
		var err error
		remains, err = LastRemains(context.Background(), h.service.store(view))
		return err
	})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return remains
}

func namesRemains(remains reconciliation.Remains, object string) bool {
	for _, target := range remains {
		for _, line := range target.Lines {
			if line.Object == object {
				return true
			}
		}
	}
	return false
}

func TestRemainsIsDerivedAndNeverStored(t *testing.T) {
	t.Parallel()
	h := remainsHarness(t)
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the destroy = %+v (%v)", result, diagnostics.Of(err))
	}
	if !namesRemains(result.Remains, "the data charlie served") || result.Remains[0].Place != reconciliation.LocationController || result.Remains[0].Lines[0].Why != "outlives this context" {
		t.Fatalf("the done destroy names the Remains %+v", result.Remains)
	}
	if last := lastRemains(t, h); !reflect.DeepEqual(last, result.Remains) {
		t.Fatalf("the last destroy left %+v, its result named %+v", last, result.Remains)
	}
	for name, area := range map[string]*memoryArea{"records": h.workspace.area, "logs": h.workspace.logArea, "runs": h.workspace.runArea} {
		area.mutex.Lock()
		for path, data := range area.files {
			for _, stored := range []string{"outlives this context", "Remains", "remains"} {
				if strings.Contains(string(data), stored) {
					t.Errorf("the %s file %s stores %q", name, path, stored)
				}
			}
		}
		area.mutex.Unlock()
	}
	if strings.Contains(string(h.workspace.evidence), "outlives this context") {
		t.Error("the mutation evidence stores a Remains phrase")
	}
}

func TestARemovalThatReplacesAnotherNamesWhatBothLeave(t *testing.T) {
	t.Parallel()
	h := remainsHarness(t)
	if last := lastRemains(t, h); last != nil {
		t.Fatalf("a done apply left the Remains %+v", last)
	}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
	if err := destroyWith(h); err == nil {
		t.Fatal("the first destroy did not fail")
	}
	if last := lastRemains(t, h); last != nil {
		t.Fatalf("a failed destroy left the Remains %+v", last)
	}
	failed := currentOperation(t, h)
	h.capability.outcomes = nil
	preview, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if _, takesCharlie := stepIDs(preview.Steps)["charlie"]; takesCharlie || !namesRemains(preview.Remains, "the data charlie served") {
		t.Fatalf("the replacing preview takes %v and names the Remains %+v", preview.Steps, preview.Remains)
	}
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the replacing destroy = %+v (%v)", result, diagnostics.Of(err))
	}
	if readOperation(t, h, currentOperation(t, h)).Replaces != failed {
		t.Fatalf("the destroy did not replace %s", failed)
	}
	if !namesRemains(result.Remains, "the data charlie served") || !namesRemains(lastRemains(t, h), "the data charlie served") {
		t.Fatalf("the replacing destroy's result names the Remains %+v", result.Remains)
	}
}

func stepIDs(steps []PlanStep) map[string]struct{} {
	ids := map[string]struct{}{}
	for _, step := range steps {
		ids[step.ID] = struct{}{}
	}
	return ids
}

func TestAStagedDestroyNamesTheClusterItKeeps(t *testing.T) {
	t.Parallel()
	machine := stagedDefinition("machine-rhel-01", reconciliation.StageMachines)
	machine.Kind, machine.Object, machine.ClusterOwners = "Machine", "rhel-01", []string{"ocp"}
	addon := stagedDefinition("addon-gitops", reconciliation.StageAddOns)
	definitions := []reconciliation.BlockDefinition{machine, addon}
	h := newPlannedHarness(t, definitions)
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = sharedResolver{
			bound: []BoundCapability{
				{Binding: CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}, Capability: h.capability},
				{Binding: CapabilityBinding{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}, Capability: probingCapability{h.capability}},
			},
			plan: CapabilityPlan{Definitions: definitions},
		}
	})
	h.capability.effects = map[string][]reconciliation.LocatedEffect{"addon-gitops": {
		reconciliation.RetainedEffect(reconciliation.EffectConfiguration, "cluster/ocp", "the objects of add-on gitops", reconciliation.RetainedOutlivesContext),
	}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("the apply: %+v", diagnostics.Of(err))
	}
	preview, err := h.service.Plan(context.Background(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{Floor: string(reconciliation.StageAddOns)}})
	if err != nil {
		t.Fatalf("%+v", diagnostics.Of(err))
	}
	want := reconciliation.Remains{{Machine: "rhel-01", Lines: []reconciliation.RemainsLine{{Object: "the objects of add-on gitops", Location: "cluster/ocp", Why: "stays on ocp, which this destroy keeps"}}}}
	if len(preview.Remains) != 1 || preview.Remains[0].Machine != want[0].Machine || len(preview.Remains[0].Lines) != 1 || preview.Remains[0].Lines[0] != want[0].Lines[0] {
		t.Fatalf("the staged preview names the Remains %+v", preview.Remains)
	}
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Command: Command{Floor: string(reconciliation.StageAddOns)}})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the staged destroy = %+v (%v)", result, diagnostics.Of(err))
	}
	if last := lastRemains(t, h); !reflect.DeepEqual(last, preview.Remains) || !reflect.DeepEqual(result.Remains, preview.Remains) {
		t.Fatalf("the staged destroy named %+v and left %+v, its preview %+v", result.Remains, last, preview.Remains)
	}
}
