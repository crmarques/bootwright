package lifecycle

import (
	"context"
	"encoding/json"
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

// WP7.3 (D-A3-N3): an edit that leaves the object list the same refuses
// apply.input-changed with the take-back remedy of any other change, since
// reverting it leaves a new revision the apply refuses the same way until B598.
func TestAnEqualPlanWithDifferentBytesRefusesWithTheTakeBackRemedy(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t, addonBinding("cluster", "nmstate"))
	f.root(t)
	f.publish("rev-2", addonBinding("cluster", "nmstate"))
	reported := refusedAs(t, func() error { _, err := apply(f.harness); return err }(), applyInputChanged, "declares the same objects")
	if strings.Contains(reported.Remediation, "revert the edit") || !strings.Contains(reported.Remediation, "destroy") {
		t.Fatalf("the remedy reads %q", reported.Remediation)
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
