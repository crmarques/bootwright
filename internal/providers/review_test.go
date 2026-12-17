package providers

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type reviewDriver struct {
	engine.Driver
	calls   int
	missing bool
}

func (d *reviewDriver) TrustSource() string { d.calls++; return "service" }
func (d *reviewDriver) diskEffects(_ diskReview, _ engine.Decision) ([]object, error) {
	if d.missing {
		return nil, diskUnproved
	}
	return []object{{"class": "data-loss"}}, nil
}

// Proves: ARCHITECTURE-12, ARCHITECTURE-S8
// Collect evidence once, only for a matching write.
func TestReviewEvidence(t *testing.T) {
	step := plan.Step{ID: "a", ServiceTag: "stable", ServiceImage: "new"}
	op := &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{step}}, Trust: map[string]engine.TrustTransition{"z": {}, "a": {}}}
	driver := &reviewDriver{}
	run := engine.Execution{Operation: op, State: &engine.State{Records: map[string]engine.Record{"a": {ServiceTag: "stable", ServiceImage: "old"}}}, Drivers: map[string]engine.Driver{"a": driver}}
	decisions := []engine.Decision{{Step: "a", Decision: "update"}}
	effects, err := ReviewEffects(run, decisions)
	if err != nil || len(effects) != 4 || effects[0]["class"] != "data-loss" || effects[1]["object"] != "Secret/a" || effects[2]["object"] != "Secret/z" || effects[3]["previousImage"] != "old" || effects[3]["image"] != "new" || driver.calls != 1 {
		t.Fatalf("effects=%v err=%v calls=%d", effects, err, driver.calls)
	}
	driver.missing = true
	if _, err = ReviewEffects(run, decisions); err != nil || decisions[0].Decision != "blocked" || driver.calls != 1 {
		t.Fatal("continued without disk evidence")
	}
	decisions[0].Step = "other"
	if _, err = ReviewEffects(run, decisions); err == nil {
		t.Fatal("accepted mismatched preview")
	}
}

// Proves: SECRETS-6, PACKAGES-15.
func TestLoginInput(t *testing.T) {
	goal := api.BindingGoal{BindingRef: "patch", TargetKind: api.Machine, TargetName: "node"}
	def := api.SecretInput{InputDefinition: api.InputDefinition{Name: "login", Required: new(false)}, Type: "usernamePassword"}
	inputs := &api.AddonInputs{Secrets: []api.SecretInput{def}}
	step := &playStep{packageStep: &packageStep{
		binding: api.BindingPlan{BindingGoal: goal},
		run:     api.Run{Package: &api.AddonSpec{Inputs: inputs}},
		step:    api.Step{Ansible: &api.AnsibleStep{Hosts: []api.HostGroup{{Target: new(true)}}, Secrets: []string{"login"}}},
	}}
	drivers := map[string]engine.Driver{"one": step}
	const ref = "patch/login"
	deny := func(ref string) {
		t.Helper()
		if _, _, err := LoginInput(drivers, ref); err == nil || step.login != nil {
			t.Fatal("unexpected login grant")
		}
	}
	deny("wrong/login")
	deny("patch/wrong")
	drivers["two"] = step
	deny(ref)
	delete(drivers, "two")
	step.run.Binding.Inputs = &api.BindingInputs{Secrets: map[string]string{"login": "existing"}}
	deny(ref)
	step.run.Binding.Inputs = nil
	inputs.Secrets[0].Required = nil
	deny(ref)
	inputs.Secrets[0] = def
	target, parts, err := LoginInput(drivers, ref)
	if err != nil || target != goal.ID()+" (login)" {
		t.Fatal(target, err)
	}
	parts["username"] = []byte("fixture")
	if string(step.login["login"]["username"]) != "fixture" {
		t.Fatal("login was not bound to the selected step")
	}
}
