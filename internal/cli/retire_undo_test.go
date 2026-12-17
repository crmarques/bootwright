package cli

import (
	"context"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

type undoDriver struct{}

func (undoDriver) Observe(context.Context, plan.Step, engine.Record) (engine.Observation, error) {
	return engine.Observation{}, nil
}
func (undoDriver) Act(context.Context, plan.Step, engine.Record) error { return nil }
func (undoDriver) Undo() string                                        { return "ansible/undo.yaml" }

// Proves: PACKAGES-25, PACKAGES-56, PACKAGES-S17
func TestRemovalRevertsAfterWithdrawal(t *testing.T) {
	c := &command{App: App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}}, path: "destroy", options: options{kind: "AddonBinding", name: "node-networks", target: "ocp-east", disposition: "remove"}}
	b := &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}, Dependencies: &api.Dependencies{Runs: map[string]api.Run{}}}
	binding := &api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: "node-networks", TargetKind: api.OpenShiftCluster, TargetName: "ocp-east"}, Delivery: "direct"}
	run := binding.ID()
	state := &engine.State{Records: map[string]engine.Record{}}
	add := func(name, action, reverts string, needs ...string) {
		step := plan.Step{ID: run + "/" + name, Object: "AddonBinding/node-networks", Binding: binding, Target: "OpenShiftCluster/ocp-east", PackageDigest: "digest", Request: name, Action: action, FlowStep: name, Reverts: reverts, Needs: needs, Timeout: "1h"}
		state.Records[step.ID] = engine.Record{Object: step.Object, Identity: step.ID, Outcome: "done", Action: action, Request: step.Request, Needs: needs, Recipe: &step, Commit: "base", Sources: map[string]string{"blueprint": "base"}}
	}
	state.Records["AddonBinding/nmstate on OpenShiftCluster/ocp-east/operator"] = engine.Record{Object: "AddonBinding/nmstate"}
	add("bridges", "direct", "", "AddonBinding/nmstate on OpenShiftCluster/ocp-east/operator")
	add("policies", "ansible", run+"/bridges", run+"/bridges")
	p, err := c.retirementSelection(b, state)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(p.Steps))
	for i, s := range p.Steps {
		ids[i] = s.ID
	}
	if !slices.Equal(ids, []string{run + "/bridges", run + "/policies"}) {
		t.Fatal("the undo must run after the withdrawal", ids)
	}
	if !slices.Contains(p.Steps[0].Needs, run+"/policies") || slices.Contains(p.Steps[1].Needs, run+"/bridges") || !slices.Contains(p.Steps[1].Needs, "AddonBinding/nmstate on OpenShiftCluster/ocp-east/operator") || p.Steps[1].Timeout != "1h" {
		t.Fatal("reversed edge lost", p.Steps)
	}
	effects := retirementEffects(p.Steps[1], state.Records[run+"/policies"], undoDriver{}, "")
	loss := effects[len(effects)-1]
	if loss["class"] != "data-loss" || loss["undo"] != "ansible/undo.yaml" || loss["step"] != run+"/policies" {
		t.Fatal("the undo is not reviewed as data loss", effects)
	}
	c.disposition = "detach"
	p, err = c.retirementSelection(b, state)
	if err != nil {
		t.Fatal(err)
	}
	if effects = retirementEffects(p.Steps[1], state.Records[run+"/policies"], undoDriver{}, ""); effects[len(effects)-1]["undo"] != nil {
		t.Fatal("detach runs no undo", effects)
	}
}
