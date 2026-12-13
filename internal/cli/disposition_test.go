package cli

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestDispositionTargets(t *testing.T) {
	c := &command{App: App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}}, path: "destroy", options: options{kind: "AddonBinding", name: "services"}}
	b := &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}, Dependencies: &api.Dependencies{Runs: map[string]api.Run{}}}
	state := &engine.State{Records: map[string]engine.Record{}}
	for _, name := range []string{"east", "west"} {
		binding := &api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: c.name, TargetKind: api.OpenShiftCluster, TargetName: name}, Delivery: "direct"}
		id := binding.ID() + "/deploy"
		step := plan.Step{ID: id, Object: "AddonBinding/services", Binding: binding, Target: "OpenShiftCluster/" + name, PackageDigest: "digest", Request: "approved"}
		state.Records[id] = engine.Record{Object: step.Object, Identity: id, Outcome: "done", Request: step.Request, Recipe: &step, Commit: "base", Sources: map[string]string{"blueprint": "base"}}
		if name == "east" {
			b.Runs[binding.ID()] = api.Run{}
		}
	}
	if _, err := c.retirementSelection(b, state); err == nil {
		t.Fatal("missing disposition")
	}
	c.disposition = "retain"
	c.target = "missing"
	if _, err := c.retirementSelection(b, state); err == nil {
		t.Fatal("unknown target")
	}
	c.target = "east"
	p, err := c.retirementSelection(b, state)
	if err != nil || len(p.Steps) != 1 || p.Steps[0].Target != "OpenShiftCluster/east" || p.Steps[0].Action != "retain" {
		t.Fatal(p, err)
	}
	c.target = ""
	c.undeclared = true
	p, err = c.retirementSelection(b, state)
	if err != nil || len(p.Steps) != 1 || p.Steps[0].Target != "OpenShiftCluster/west" {
		t.Fatal(p, err)
	}
	op := &engine.Operation{Command: "destroy", ID: "test", Plan: p}
	retirement := engine.Retirement{Operation: op, State: state, Save: func(*engine.State) error { return nil }}
	preview, err := retirement.Preview(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = retirement.Execute(t.Context(), preview); err != nil {
		t.Fatal(err)
	}
	state.Records["Machine/host"] = engine.Record{Object: "Machine/host"}
	c.name, c.kind = "", ""
	if _, err := c.retirementSelection(b, state); err == nil {
		t.Fatal("retention mixed with removal")
	}
	delete(state.Records, "Machine/host")
	if len(state.Records) != 2 || state.Records[p.Steps[0].ID].Disposition != "retain" || len(state.Retired) != 0 {
		t.Fatal("lost active records")
	}
}
