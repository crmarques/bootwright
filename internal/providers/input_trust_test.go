package providers

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Proves: PACKAGES-58, PACKAGES-S18, SAFETY-21, OS-67
func TestInputTrustEffect(t *testing.T) {
	values := map[string]any{"contentBaseURL": "https://sat-b.example.com/pulp/content"}
	d := &playStep{packageStep: &packageStep{runtime: &runtime{b: &blueprint.Admission{Dependencies: &api.Dependencies{}}},
		run:     api.Run{Binding: api.AddonBindingSpec{Inputs: &api.BindingInputs{Values: values}}},
		binding: api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: "tiebreaker-update", TargetKind: api.Machine, TargetName: "arbiter"}},
		step: api.Step{Ansible: &api.AnsibleStep{Values: []string{"reregisterFrom", "contentBaseURL"},
			Trust: &api.StepTrust{Action: "re-register", InputRef: "reregisterFrom", Shows: []string{"contentBaseURL"}}}}}}
	step := plan.Step{ID: "AddonBinding/tiebreaker-update/Machine/arbiter/update", Request: "request"}
	op := &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{step}}}
	run := engine.Execution{Operation: op, State: &engine.State{Records: map[string]engine.Record{}}, Drivers: map[string]engine.Driver{step.ID: d}}
	review := func(decision string) []map[string]any {
		effects, err := ReviewEffects(run, []engine.Decision{{Step: step.ID, Decision: decision}})
		if err != nil {
			t.Fatal(err)
		}
		return effects
	}
	for _, unset := range []any{nil, "", false} {
		values["reregisterFrom"] = unset
		if effects := review("create"); len(effects) != 0 {
			t.Fatal("an unset input asked for consent", unset, effects)
		}
	}
	values["reregisterFrom"] = "sat-a.example.com"
	effects := review("create")
	if len(effects) != 1 {
		t.Fatal(effects)
	}
	effect := effects[0]
	inputs, _ := effect["inputs"].(map[string]any)
	if effect["class"] != "trust" || effect["action"] != "re-register" || effect["object"] != "Machine/arbiter" || effect["binding"] != "tiebreaker-update" ||
		effect["request"] != "request" || inputs["reregisterFrom"] != "sat-a.example.com" || inputs["contentBaseURL"] != values["contentBaseURL"] || len(inputs) != 2 {
		t.Fatal(effect)
	}
	if effects := review("verify"); len(effects) != 0 {
		t.Fatal("a read-only decision asked for consent", effects)
	}
}
