package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
)

type markedPool struct{ creator string }

func (d markedPool) Observe(_ context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	o := engine.Observation{State: "present", Identity: "fsid/pool-7", Pin: "fsid/pool-7", Verified: true}
	if r.Creator == "" {
		o.TakeBack = &engine.TakeBack{Mark: "ctx-" + strings.Repeat("a", 32), Creator: d.creator}
	}
	return o, nil
}

func (markedPool) Act(context.Context, plan.Step, engine.Record) error { return nil }

func applyWith(set func(*command)) *command {
	c := &command{path: "apply"}
	set(c)
	return c
}

// Proves: SAFETY-9, SAFETY-10, SAFETY-21, SAFETY-S7
func TestTakeBackIsSensitiveInPreview(t *testing.T) {
	step := plan.Step{ID: "CephPool/fdf-hub-west-rbd", Object: "CephPool/fdf-hub-west-rbd", Action: "configure", Request: "r"}
	preview := func(creator string, c *command) (*reviewPlan, error) {
		op := &engine.Operation{ID: "op-new", Plan: &plan.Plan{Steps: []plan.Step{step}}}
		run := engine.Execution{State: &engine.State{}, Operation: op, Drivers: map[string]engine.Driver{step.ID: markedPool{creator}}}
		decisions := run.Preview(t.Context(), true)
		effects, err := providers.ReviewEffects(run, decisions)
		if err != nil {
			t.Fatal(err)
		}
		view := review(op.Plan, decisions)
		return view, c.sensitive("owner", "scope", nil, map[string]string{"blueprint": "a1"}, effects, map[string]any{"plan": view})
	}
	dry := &command{path: "apply"}
	dry.dry = true
	view, err := preview("op-old", dry)
	if err != nil || len(view.Effects) != 1 || dry.operationInfo.AcceptanceID == "" {
		t.Fatal(view, err)
	}
	effect := view.Effects[0]
	if effect["class"] != "trust" || effect["action"] != "take back" || effect["kind"] != "CephPool" || effect["name"] != "fdf-hub-west-rbd" || effect["identity"] != "fsid/pool-7" || effect["creator"] != "op-old" {
		t.Fatal(effect)
	}
	if view.Objects[0].Steps[0].Decision != "record" {
		t.Fatal(view.Objects[0].Steps[0])
	}
	id := dry.operationInfo.AcceptanceID
	if _, err = preview("op-old", applyWith(func(c *command) { c.yes = true })); err == nil || !strings.HasPrefix(err.Error(), "safety.acceptance-required") {
		t.Fatal("--yes accepted a take back", err)
	}
	if _, err = preview("op-old", applyWith(func(c *command) { c.accept = id })); err != nil {
		t.Fatal(err)
	}
	if _, err = preview("op-other", applyWith(func(c *command) { c.accept = id })); err == nil {
		t.Fatal("an id accepted a take back of another creation")
	}
}
