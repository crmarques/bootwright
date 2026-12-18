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
	bound := &api.BindingInputs{Values: values, Secrets: map[string]string{"satelliteTrust": "satellite-ca-bundle"}}
	step := plan.Step{ID: "AddonBinding/tiebreaker-update/Machine/arbiter/update", Request: "request"}
	op := &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{step}}, SecretVersions: map[string]string{"satellite-ca-bundle": "v7"}}
	d := &playStep{packageStep: &packageStep{runtime: &runtime{b: &blueprint.Admission{Dependencies: &api.Dependencies{}}, op: op},
		run:     api.Run{Binding: api.AddonBindingSpec{Inputs: bound}},
		binding: api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: "tiebreaker-update", TargetKind: api.Machine, TargetName: "arbiter"}},
		step: api.Step{Ansible: &api.AnsibleStep{Values: []string{"reregisterFrom", "contentBaseURL"}, Secrets: []string{"satellite", "satelliteTrust"},
			Trust: &api.StepTrust{Action: "re-register", InputRef: "reregisterFrom", Shows: []string{"contentBaseURL"}}}}}}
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
	// The consent binds the pinned version of each bound Secret, never its content.
	secrets, _ := effect["secrets"].(map[string]any)
	if trust, _ := secrets["satelliteTrust"].(map[string]any); len(secrets) != 1 || trust["secret"] != "satellite-ca-bundle" || trust["version"] != "v7" {
		t.Fatal(effect)
	}
	op.SecretVersions["satellite-ca-bundle"] = "v8"
	if again := review("create"); again[0]["secrets"].(map[string]any)["satelliteTrust"].(map[string]any)["version"] != "v8" {
		t.Fatal("a replaced CA bundle kept the earlier consent", again)
	}
	if effects := review("verify"); len(effects) != 0 {
		t.Fatal("a read-only decision asked for consent", effects)
	}
	bound.From = map[string]api.BindingOutput{"reregisterFrom": {BindingRef: "producer", OutputRef: "server"}}
	decisions := []engine.Decision{{Step: step.ID, Decision: "create"}}
	if effects, err := ReviewEffects(run, decisions); err != nil || len(effects) != 0 || decisions[0].Decision != "blocked" || decisions[0].Reason != "safety.unknown-state" {
		t.Fatal("a pending consent input did not block only its step", effects, err, decisions)
	}
}
