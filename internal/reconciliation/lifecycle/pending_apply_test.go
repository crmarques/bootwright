package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// pendingHarness declares a storage cluster with no node beside the
// discovery Machine example-node, whose inventory is missing; with waits the
// storage cluster's step waits on the Machine's installation.
func pendingHarness(t *testing.T, waits bool) *harness {
	t.Helper()
	h := automaticHarnessFor(t, reconciliation.ObjectRef{Kind: string(api.Machine), Object: "example-node", Family: reconciliation.EveryBlock})
	controller := api.MapValue(api.FieldValue{Name: "machineRef", Value: api.StringValue("controller")})
	catalog := api.NewCatalog([]api.Object{
		api.NewObject(api.Environment, "lab", api.Value{}, api.MapValue(api.FieldValue{Name: "controller", Value: controller})),
		api.NewObject(api.CephCluster, "storage", api.Value{}, api.MapValue()),
	})
	h.reconfigure(func(c *TestConfig) { c.Compiler = testCompiler{state: compilation.NewState(catalog, catalog, nil)} })
	core := stagedDefinition("storage-core", reconciliation.StageClusters)
	if waits {
		core = stagedDefinition("storage-core", reconciliation.StageClusters, "installation")
	}
	core.Kind, core.Object = string(api.CephCluster), "storage"
	h.capability.definitions = append(h.capability.definitions, core)
	h.reconfigure(func(c *TestConfig) {
		c.Options.EffectBearing = func(api.Object) (Bearing, bool) { return Bearing{}, false }
	})
	h.reconfigure(func(c *TestConfig) { c.Options.Preparations[0].Bearing = h.service.options.EffectBearing })
	return h
}

// A scoped apply freezes only what no missing inventory outside its selection
// holds, warns for the Machine whose steps wait, and a later plain apply
// prepares that Machine and adds its steps under their own authorization.
func TestAScopedApplyInstallsWhatNoMissingInventoryHolds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := pendingHarness(t, false)
	preview, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName, Clusters: []string{"storage"}})
	if err != nil {
		t.Fatalf("the scoped preview: %v", diagnostics.Of(err))
	}
	if !slices.ContainsFunc(preview.Warnings, func(warning diagnostics.Diagnostic) bool {
		return warning.Code == "apply.inventory-pending" && strings.Contains(warning.Message, "2 steps wait for the disk inventory of Machine/example-node")
	}) {
		t.Fatalf("the scoped preview warns %+v", preview.Warnings)
	}
	result, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, Clusters: []string{"storage"}, SkipConfirmation: true, Unattended: true})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || slices.Contains(h.capability.applies, "inventory") || slices.Contains(h.capability.applies, "installation") || !slices.Contains(h.capability.applies, "storage-core") {
		t.Fatalf("the scoped apply = %+v, %v, effects %v", result, diagnostics.Of(err), h.capability.applies)
	}
	_, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true, Unattended: true})
	if firstCode(err) != "authorize.missing" || !slices.Contains(h.capability.applies, "inventory") || slices.Contains(h.capability.applies, "installation") {
		t.Fatalf("the plain apply after it: %v, effects %v", diagnostics.Of(err), h.capability.applies)
	}
	plan, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || len(plan.Authorizations) != 1 {
		t.Fatalf("the addition preview = %+v, %v", plan, diagnostics.Of(err))
	}
	result, err = h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, Authorizations: plan.Authorizations, SkipConfirmation: true, Unattended: true})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || h.capability.applies[len(h.capability.applies)-1] != "installation" {
		t.Fatalf("the addition = %+v, %v, effects %v", result, diagnostics.Of(err), h.capability.applies)
	}
}

func TestRestorePreparationDoesNotIncludeInventoryOutsideTheSelection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := pendingHarness(t, false)
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		decision := h.service.serving(command{}).decider(nil)
		scope, err := decision.restorePreparation(ctx, view)
		if err != nil || scope == nil || !slices.Equal(scope.Targets, []string{"example-node"}) {
			t.Fatalf("full restore preparation = %+v, %v", scope, diagnostics.Of(err))
		}
		decision.selection = reconciliation.Selection{Clusters: []string{"storage"}}
		scope, err = decision.restorePreparation(ctx, view)
		if err != nil || scope != nil {
			t.Fatalf("scoped restore preparation = %+v, %v", scope, diagnostics.Of(err))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A selected target every one of whose steps waits for a missing inventory
// outside the selection refuses, naming the Machine and the discovery exit.
func TestASelectionWhoseEveryStepIsPendingNamesTheMissingInventory(t *testing.T) {
	t.Parallel()
	h := pendingHarness(t, true)
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, Clusters: []string{"storage"}, SkipConfirmation: true, Unattended: true})
	reported := diagnostics.Of(err)
	if firstCode(err) != "apply.target-before-preparation" || len(h.capability.applies) != 0 ||
		!strings.Contains(reported[0].Message, "Machine/example-node") || !strings.Contains(reported[0].Remediation, "machine discover --context "+testContextName+" --name example-node --stage controller") {
		t.Fatalf("a wholly pending target: %+v, effects %v", reported, h.capability.applies)
	}
}

// A Machine the lineage already owns is never pendable, so its owned steps
// are never cut from a fresh plan and read as removed.
func TestAMachineTheLineageOwnsIsNeverPendable(t *testing.T) {
	t.Parallel()
	h := pendingHarness(t, false)
	ctx := context.Background()
	selection := reconciliation.Selection{Clusters: []string{"storage"}}
	owned := []reconciliation.BlockDefinition{{ID: "installation", Kind: string(api.Machine), Object: "example-node"}}
	err := h.workspace.ReadLifecycle(ctx, testContextName, func(view View) error {
		planner := h.service.serving(command{})
		state, err := planner.compile(ctx, view)
		if err != nil {
			return err
		}
		if pendable, err := planner.pendable(ctx, view, state, selection, false, nil); err != nil || !slices.Equal(pendable, []string{"example-node"}) {
			t.Errorf("with nothing owned the pendable Machines are %v, %v", pendable, err)
		}
		if pendable, err := planner.pendable(ctx, view, state, selection, false, owned); err != nil || len(pendable) != 0 {
			t.Errorf("with its installation owned the pendable Machines are %v, %v", pendable, err)
		}
		if pendable, err := planner.pendable(ctx, view, state, reconciliation.Selection{}, false, nil); err != nil || len(pendable) != 0 {
			t.Errorf("an unscoped apply has the pendable Machines %v, %v", pendable, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Diff over the lineage of a scoped apply plans with every unowned Machine
// missing its inventory pendable, so it names no missing inventory.
func TestDiffOverAPendingInstallDoesNotRefuse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := pendingHarness(t, false)
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, Clusters: []string{"storage"}, SkipConfirmation: true, Unattended: true}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	diff, err := h.service.Diff(ctx, DiffRequest{ContextName: testContextName})
	if err != nil || diff.Plan.Reason != "" {
		t.Fatalf("diff over the pending install = %+v, %v", diff, diagnostics.Of(err))
	}
}

func TestUpdatePolicyKeepsPendingPreparationOutOfTheInertVerdict(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h := pendingHarness(t, false)
	_, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, Clusters: []string{"storage"}, SkipConfirmation: true, Unattended: true})
	if err != nil {
		t.Fatalf("scoped apply = %+v", diagnostics.Of(err))
	}
	h.update("rev-2", diffSources("kind: Environment\n# only a comment\n"))
	policy, err := h.service.Diff(ctx, DiffRequest{ContextName: testContextName, UpdatePolicy: true})
	if err != nil || policy.UpdatePolicy.Verdict != "blocked" || !slices.Contains(policy.UpdatePolicy.Reasons, "lifecycle-unsupported") {
		t.Fatalf("update policy = %+v (%v)", policy, diagnostics.Of(err))
	}
	preview, err := h.service.Plan(ctx, PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err != nil || !slices.Contains(previewStepIDs(preview.Steps), "inventory") {
		t.Fatalf("plain apply preview = %+v (%v)", preview, diagnostics.Of(err))
	}
}
