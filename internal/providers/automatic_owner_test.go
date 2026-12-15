package providers

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: GIT-6
func TestAutomaticOwnerReview(t *testing.T) {
	ctx := t.Context()
	base, _ := cloudRuntime(t)
	b := base.b
	account := object{"username": "manager", "displayName": "GitOps Manager", "email": "manager@example.test"}
	token := object{"lifetimeDays": 90}
	for _, run := range b.Runs {
		if run.Binding.Addon.Name == "gitlab" {
			run.Binding.Inputs.Values["management"] = object{"enrollment": "automatic", "account": account, "token": token}
		}
	}
	p, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	store := workspace.Store{Root: t.TempDir(), Account: "operator"}
	active, err := store.Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	op := &engine.Operation{Plan: p}
	if err = active.PinCredentials(op, false); err != nil {
		t.Fatal(err)
	}
	rt := newRuntime(active, b, op)
	const name = "gitlab-owner-token"
	s := rt.steps["Secret/"+name]
	d, err := rt.ownerEnrollment(s, workspace.SecretDriver{Context: active, Spec: &api.SecretSpec{Type: "token"}, Pins: op.SecretVersions})
	if err != nil {
		t.Fatal(err)
	}
	if o, err := d.Observe(ctx, s, engine.Record{}); err != nil || o.State != "absent" {
		t.Fatalf("fresh enrollment %v %v", o, err)
	}
	run := engine.Execution{Operation: &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{s}}}, State: &engine.State{}, Drivers: map[string]engine.Driver{s.ID: d}}
	effects, err := ReviewEffects(run, []engine.Decision{{Step: s.ID, Decision: "create"}})
	if err != nil || len(effects) != 1 || effects[0]["class"] != "trust" || effects[0]["object"] != s.Object || !strings.Contains(effects[0]["source"].(string), "manager") {
		t.Fatal("missing enrollment approval")
	}
	if err = d.Act(ctx, s, engine.Record{}); err != installFirst {
		t.Fatalf("accepted missing installation: %v", err)
	}
	if _, err = d.Observe(ctx, s, engine.Record{Identity: "previous"}); err == nil {
		t.Fatal("attempted re-enrollment")
	}
	if err = d.slot.Reserve(); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Observe(ctx, s, engine.Record{}); err == nil {
		t.Fatal("replayed uncertain dispatch")
	}
	for _, bad := range []struct {
		field object
		key   string
		value any
	}{
		{account, "username", "root"}, {account, "email", "invalid"}, {token, "lifetimeDays", 91}, {token, "password", "forbidden"},
	} {
		original := bad.field[bad.key]
		bad.field[bad.key] = bad.value
		if _, err = plan.Build(b, nil, false); err == nil {
			t.Fatal("accepted invalid", bad.key)
		}
		bad.field[bad.key] = original
	}
}
