package cli

import (
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func TestInterruptedWorkOutcomes(t *testing.T) {
	steps := []plan.Step{
		{ID: "first", Object: "Machine/one", Action: "provision"},
		{ID: "other", Object: "Machine/two", Action: "provision"},
		{ID: "last", Object: "Machine/one", Action: "install"},
		{ID: "unused", Object: "Machine/three", Action: "provision"},
	}
	var decisions []engine.Decision
	for _, s := range steps {
		decisions = append(decisions, engine.Decision{Step: s.ID, Decision: "create"})
	}
	p := review(&plan.Plan{Steps: steps}, decisions)
	state := &engine.State{Records: map[string]engine.Record{
		"first":  {Outcome: "done", Operation: "new"},
		"last":   {Outcome: "unknown", Operation: "new"},
		"other":  {Outcome: "failed", Operation: "new"},
		"unused": {Outcome: "done", Operation: "previous"},
	}}
	c := command{}
	c.finish(p, state, &engine.Operation{ID: "new", ContinuedFrom: "previous"})
	objects := c.result.(map[string]any)["objects"].([]objectResult)
	if len(objects) != 3 || objects[0].Outcome != "unknown" || objects[1].Outcome != "failed" || objects[2].Outcome != "blocked" {
		t.Fatal(objects)
	}
	if c.operationInfo.ContinuedFrom != "previous" || c.operationInfo.ID != "new" {
		t.Fatal("missing continuation information")
	}
}
