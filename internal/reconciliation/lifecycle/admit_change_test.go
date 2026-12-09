package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func changePlan(t *testing.T, definitions ...reconciliation.BlockDefinition) reconciliation.Plan {
	t.Helper()
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func waiting(id string, dependencies ...string) reconciliation.BlockDefinition {
	block := definition(id)
	block.Dependencies = dependencies
	return block
}

// WP7.3 (TE M4): admitChange gives every difference between the lineage and
// the fresh plan one claim of its flow, or names it unclaimed, and every field
// an additive apply changes must be claimed by an added block's answer.
func TestAdmitChangeClaimsEveryDifference(t *testing.T) {
	t.Parallel()
	done := reconciliation.BlockStates{"a": reconciliation.BlockDone, "b": reconciliation.BlockDone}
	lineage := changePlan(t, definition("a"), waiting("b", "a"))
	changed := definition("b")
	changed.Dependencies, changed.Request = []string{"a"}, json.RawMessage(`{"name":"b","x":1}`)
	binding := desiredstate.ObjectDelta{Kind: api.ClusterAddonBinding, Name: "x", Action: desiredstate.DeltaAdd}
	edited := desiredstate.ObjectDelta{Kind: api.Network, Name: "n", Action: desiredstate.DeltaReplace, Fields: []desiredstate.FieldChange{{Path: []string{"spec", "mtu"}, Action: desiredstate.DeltaReplace}}}
	for name, test := range map[string]struct {
		lineage, fresh reconciliation.Plan
		owned          changeOwnership
		fields         desiredstate.FieldDelta
		flow           changeFlow
		claims         map[string]changeClaim
		unclaimed      string
		field          bool
	}{
		"add": {lineage: lineage, fresh: changePlan(t, definition("a"), waiting("b", "a"), waiting("c", "b")), owned: changeOwnership{states: done, claimed: []AddedObject{{Kind: "ClusterAddonBinding", Name: "x"}}},
			fields: desiredstate.FieldDelta{Objects: []desiredstate.ObjectDelta{binding}}, flow: changeAdditive, claims: map[string]changeClaim{"c": claimAdd}},
		"recreate":                        {lineage: changePlan(t, definition("a")), fresh: lineage, owned: changeOwnership{states: done, restorable: []string{"b"}}, flow: changeRestoring, claims: map[string]changeClaim{"b": claimRecreate}},
		"taken-back":                      {lineage: changePlan(t, definition("a")), fresh: changePlan(t, definition("a")), owned: changeOwnership{states: done, restorable: []string{"b"}}, flow: changeRestoring, claims: map[string]changeClaim{"b": claimTakenBack}},
		"a new step no destroy took back": {lineage: changePlan(t, definition("a")), fresh: lineage, owned: changeOwnership{states: done}, flow: changeRestoring, unclaimed: "b"},
		"keep-frozen":                     {lineage: lineage, fresh: changePlan(t, definition("a"), definition("b")), owned: changeOwnership{states: done}, flow: changePrepared, claims: map[string]changeClaim{"b": claimKeepFrozen}},
		"a started step that would wait for a new one": {lineage: lineage, fresh: changePlan(t, definition("a"), waiting("b", "a", "c"), definition("c")), owned: changeOwnership{states: done}, flow: changePrepared,
			claims: map[string]changeClaim{"c": claimAdd}, unclaimed: "b"},
		"merged-edges": {lineage: lineage, fresh: changePlan(t, definition("a"), definition("b")), owned: changeOwnership{states: reconciliation.BlockStates{"a": reconciliation.BlockDone}}, flow: changeContinuation, claims: map[string]changeClaim{"b": claimMergedEdges}},
		"an edge over a started step in a continuation":  {lineage: changePlan(t, definition("a"), definition("b")), fresh: changePlan(t, waiting("a", "b"), definition("b")), owned: changeOwnership{states: reconciliation.BlockStates{"a": reconciliation.BlockDone}}, flow: changeContinuation, unclaimed: "a"},
		"an edge a started step drops in a continuation": {lineage: lineage, fresh: changePlan(t, definition("a"), definition("b")), owned: changeOwnership{states: done}, flow: changeContinuation, claims: map[string]changeClaim{"b": claimMergedEdges}},
		"an unclaimed request":                           {lineage: lineage, fresh: changePlan(t, definition("a"), changed), owned: changeOwnership{states: done}, flow: changeAdditive, unclaimed: "b"},
		"an unclaimed field path": {lineage: lineage, fresh: changePlan(t, definition("a"), waiting("b", "a"), waiting("c", "b")), owned: changeOwnership{states: done, claimed: []AddedObject{{Kind: "ClusterAddonBinding", Name: "x"}}},
			fields: desiredstate.FieldDelta{Objects: []desiredstate.ObjectDelta{binding, edited}}, flow: changeAdditive, claims: map[string]changeClaim{"c": claimAdd}, field: true},
		"an equal plan": {lineage: lineage, fresh: lineage, owned: changeOwnership{states: done}, flow: changeAdditive},
	} {
		t.Run(name, func(t *testing.T) {
			admitted := admitChange(test.lineage, test.owned, test.fresh, test.fields, test.flow)
			if len(admitted.claims) != len(test.claims) {
				t.Fatalf("claims %v, want %v", admitted.claims, test.claims)
			}
			for block, claim := range test.claims {
				if admitted.claims[block] != claim {
					t.Errorf("claims %v, want %v", admitted.claims, test.claims)
				}
			}
			if unclaimed := len(admitted.unclaimed) != 0; unclaimed != (test.unclaimed != "") || unclaimed && admitted.unclaimed[0].Block != test.unclaimed {
				t.Errorf("unclaimed %+v, want %q", admitted.unclaimed, test.unclaimed)
			}
			if (admitted.field != "") != test.field {
				t.Errorf("the unclaimed field reads %q", admitted.field)
			}
		})
	}
}

// WP7.3: a build that orders a started lineage step differently, under an
// input that adds an instance, keeps that step's frozen edges and warns,
// where it refused apply.not-an-addition before.
func TestAnEdgeOnlyChangeOverAStartedLineageBlockKeepsItFrozenWithAWarning(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t, addonBinding("cluster", "nmstate", "kubevirt"))
	root := f.root(t)
	f.capability.rewire = map[string][]string{"addon-kubevirt": {"addon-nmstate"}}
	f.publish("rev-2", addonBinding("cluster", "nmstate", "kubevirt", "metallb"))
	presented := len(f.presenter.presented)
	if result, err := apply(f.harness); err != nil || result.Receipt.State != "done" {
		t.Fatalf("the addition over a reordered step refused: %+v (%v)", result, diagnostics.Of(err))
	}
	head, plan := currentRecord(t, f.harness)
	if head.Predecessor != root.ID || len(plan.Blocks) != 1 || plan.Blocks[0].ID != "addon-metallb" {
		t.Fatalf("the addition registered %+v with %+v", head, plan.Blocks)
	}
	var warned []string
	for _, result := range f.presenter.presented[presented:] {
		for _, warning := range result.Warnings {
			if warning.Code == applyEdgesKeptFrozen.Code && strings.Contains(warning.Message, "addon-kubevirt") && strings.Contains(warning.Message, "dependency addon-nmstate added") {
				warned = append(warned, warning.Message)
			}
		}
	}
	if len(warned) != 1 {
		t.Fatalf("the apply warned %v", warned)
	}
}

// WP7.7 settles a byte edit whose objects, plan and contracts stay the same.
func TestAnEqualPlanWithDifferentBytesSettlesTheNewRevisionWithoutSteps(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t, addonBinding("cluster", "nmstate"))
	root := f.root(t)
	before := len(f.capability.executions)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	result, err := apply(f.harness)
	if err != nil || result == nil || result.Receipt.State != "done" || len(result.Steps) != 0 || len(f.capability.executions) != before {
		t.Fatalf("settling the byte edit = %+v (%+v), executed %d steps", result, diagnostics.Of(err), len(f.capability.executions)-before)
	}
	head, settled := currentRecord(t, f.harness)
	if head.Predecessor != root.ID || head.Revision != fixtureRevision("rev-2") || len(settled.Blocks) != 0 {
		t.Fatalf("the settled registration = %+v with %+v", head, settled.Blocks)
	}
}

// B2086 (WP7.3): after a staged destroy, an edit that no re-created step
// carries out refuses, where the restore registered it and nothing ran it.
func TestARestoringApplyRefusesAnEditNoStepCarriesOut(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	compiler := sourcesCompiler{states: map[string]*compilation.State{}, errs: map[string]error{}}
	compiler.states[digestOf(h.workspace.inputs)] = diffState(providerOf("idp", "https://one.example.test"))
	h.reconfigure(func(c *TestConfig) { c.Compiler = compiler })
	completeApply(t, h)
	stagedDestroy(t, h, reconciliation.StageClusters)
	sources := diffSources("kind: Environment\n# edited\n")
	compiler.states[digestOf(sources)] = diffState(providerOf("idp", "https://two.example.test"))
	h.update("rev-edited", sources)
	before, _ := durableOperation(t, h)
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	reported := refusedAs(t, err, applyKeptBlockChanged, "changes OIDCProvider/idp", "no step the restore re-creates carries it out")
	if !strings.HasPrefix(reported.Remediation, "revert the edit") {
		t.Fatalf("the remedy reads %q", reported.Remediation)
	}
	if after, _ := durableOperation(t, h); after.ID != before.ID {
		t.Fatalf("the refused restore registered %s", after.ID)
	}
}

// Review of WP7.3 (N1): a kept step whose fresh plan makes it wait for a step
// the staged destroy took back refuses apply.kept-block-changed with the
// staged remedy before anything registers, not a damaged lineage.
func TestARestoringApplyRefusesAKeptStepThatWouldWaitForATakenBackOne(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{
		stagedDefinition("alpha", reconciliation.StageInfrastructureServices),
		stagedDefinition("bravo", reconciliation.StageInfrastructureServices),
		stagedDefinition("charlie", reconciliation.StageClusters),
	})
	completeApply(t, h)
	stagedDestroy(t, h, reconciliation.StageClusters)
	h.capability.definitions[1].Dependencies = []string{"charlie"}
	before, _ := durableOperation(t, h)
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	reported := refusedAs(t, err, applyKeptBlockChanged, "kept the step bravo", "would freeze it differently")
	if !strings.Contains(reported.Remediation, "destroy --dry-run") {
		t.Fatalf("the remedy reads %q", reported.Remediation)
	}
	if after, _ := durableOperation(t, h); after.ID != before.ID {
		t.Fatalf("the refused restore registered %s", after.ID)
	}
}

// restoredUnder completes an apply of h, takes back its clusters stage, then
// selects an input whose objects differ, which changeDefinitions plans.
func restoredUnder(t *testing.T, h *harness, before, after []api.Object, changeDefinitions func([]reconciliation.BlockDefinition) []reconciliation.BlockDefinition) error {
	t.Helper()
	compiler := sourcesCompiler{states: map[string]*compilation.State{}, errs: map[string]error{}}
	compiler.states[digestOf(h.workspace.inputs)] = diffState(before...)
	h.reconfigure(func(c *TestConfig) { c.Compiler = compiler })
	completeApply(t, h)
	stagedDestroy(t, h, reconciliation.StageClusters)
	sources := diffSources("kind: Environment\n# edited\n")
	compiler.states[digestOf(sources)] = diffState(after...)
	h.update("rev-edited", sources)
	h.capability.definitions = changeDefinitions(h.capability.definitions)
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	return err
}

// Review of WP7.3 (N2, D-A3-N2): a partial restore whose input drops an
// object the staged destroy took back is admitted: the dropped step carries
// its own drop.
func TestAPartialRestoreThatDropsATakenBackObjectIsAdmitted(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, append(chainedDefinitions(), stagedDefinition("delta", reconciliation.StageClusters, "bravo")))
	err := restoredUnder(t, h, []api.Object{providerOf("idp", "https://one.example.test"), providerOf("other", "https://other.example.test")},
		[]api.Object{providerOf("idp", "https://one.example.test")},
		func(definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
			return slices.DeleteFunc(definitions, func(block reconciliation.BlockDefinition) bool { return block.ID == "delta" })
		})
	if err != nil {
		t.Fatalf("the partial restore refused: %+v", diagnostics.Of(err))
	}
	if !slices.Contains(h.capability.applies, "charlie") || len(slices.DeleteFunc(slices.Clone(h.capability.applies), func(id string) bool { return id != "delta" })) != 1 {
		t.Fatalf("the restore ran %v", h.capability.applies)
	}
}

// D-A3b-N2: an edge-only difference of a re-created step carries no edit, so
// an edit whose only effect on the plan is such an edge refuses
// apply.kept-block-changed.
func TestAnEditCarriedOnlyByAReCreatedStepsEdgesRefuses(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, chainedDefinitions())
	err := restoredUnder(t, h, []api.Object{providerOf("idp", "https://one.example.test")}, []api.Object{providerOf("idp", "https://two.example.test")},
		func(definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
			definitions[2].Dependencies = []string{"alpha", "bravo"}
			return definitions
		})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != applyKeptBlockChanged.Code {
		t.Fatalf("the restore reported %+v (%v), want apply.kept-block-changed", reported, err)
	}
}
