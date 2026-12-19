package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: APPLY-2, PLAN-35, PLAN-41, OUTPUT-14.
func TestUndeclaredOwnedNoteKeepsExitCode(t *testing.T) {
	var out bytes.Buffer
	fixture := &timeFixture{t: t}
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: fixture, Out: &out, Err: &out}
	run := func(args ...string) []struct {
		Code, Class string
		Next        []string
		Details     map[string]any
	} {
		t.Helper()
		out.Reset()
		if code := app.Run(t.Context(), append(args, "-o", "json")); code != 0 {
			t.Fatalf("%v returned %d: %s", args, code, out.String())
		}
		var doc struct {
			OK          bool
			ExitCode    int
			Diagnostics []struct {
				Code, Class string
				Next        []string
				Details     map[string]any
			}
		}
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil || !doc.OK || doc.ExitCode != 0 {
			t.Fatal(err, out.String())
		}
		return doc.Diagnostics
	}
	run("context", "init", "--name", "test", "--from-dir", "../../examples/standalone/input-files", "--yes")
	if notes := run("apply", "--context", "test", "--yes"); len(notes) != 0 {
		t.Fatal("declared objects reported", notes)
	}
	without := t.TempDir()
	for _, file := range []string{"controller.yaml", "environment.yaml"} {
		data, err := os.ReadFile("../../examples/standalone/input-files/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(without, file), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	run("git", "update", "--context", "test", "--from-dir", without, "--yes")
	for _, args := range [][]string{{"apply", "--context", "test", "--dry-run"}, {"diff", "--context", "test"}, {"diff", "--context", "test"}} {
		notes := run(args...)
		if len(notes) != 1 || notes[0].Code != "apply.undeclared-owned" || notes[0].Class != "note" ||
			len(notes[0].Next) != 1 || notes[0].Next[0] != "bootwright destroy --context test --undeclared --kind NTPServer --name time --dry-run" {
			t.Fatalf("%v: %+v", args, notes)
		}
	}
	if fixture.removed {
		t.Fatal("reported object was removed")
	}
	destroy := []string{"destroy", "--context", "test", "--undeclared", "--yes"}
	if app.Run(t.Context(), destroy) == 0 {
		t.Fatal("the lost stop reply must interrupt the removal")
	}
	app.reviewWorker = func(s plan.Step, r engine.Record) error {
		return admitted(s.ID == "NTPServer/time" && r.StopRequired && fixture.stopped)
	}
	pending, err := app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	state, err := pending.Records()
	if err != nil || state.Last == nil || state.Last.Complete || state.Records["NTPServer/time"].Outcome != "retiring" {
		t.Fatal("missing unfinished removal", err)
	}
	run("operation", "resume", "--context", "test", "--id", state.Last.ID, "--yes")
	if !fixture.removed {
		t.Fatal("removal did not finish")
	}
	for _, args := range [][]string{{"apply", "--context", "test", "--dry-run"}, {"diff", "--context", "test"}} {
		if notes := run(args...); len(notes) != 0 {
			t.Fatalf("%v: removed object still reported: %+v", args, notes)
		}
	}
}

// Proves: APPLY-2.
func TestUndeclaredOwnedNotes(t *testing.T) {
	c := &command{App: App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}}, options: options{context: "test"}}
	binding := &api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: "policies", TargetKind: api.OpenShiftCluster, TargetName: "west"}, Delivery: "direct"}
	declared := &api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: "policies", TargetKind: api.OpenShiftCluster, TargetName: "east"}, Delivery: "direct"}
	b := &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}, Dependencies: &api.Dependencies{Runs: map[string]api.Run{declared.ID(): {}}}}
	state := &engine.State{Records: map[string]engine.Record{
		"Secret/token":         {Object: "Secret/token", Action: "verify", Creator: "apply", Outcome: "done"},
		"Machine/unfinished":   {Object: "Machine/unfinished"},
		"Machine/failed":       {Object: "Machine/failed", Creator: "apply", Outcome: "failed"},
		binding.ID() + "/run":  {Object: "AddonBinding/policies", Creator: "apply", Outcome: "done", Recipe: &plan.Step{Binding: binding}},
		declared.ID() + "/run": {Object: "AddonBinding/policies", Creator: "apply", Outcome: "done", Recipe: &plan.Step{Binding: declared}},
	}}
	c.undeclaredNotes(b, state)
	if len(c.notes) != 2 || c.notes[0].Details["object"].(map[string]string)["name"] != "failed" {
		t.Fatalf("%+v", c.notes)
	}
	run := c.notes[1]
	if run.Code != "apply.undeclared-owned" || len(run.Details["alternatives"].([]string)) != 3 ||
		run.Next != "bootwright destroy --context test --undeclared --kind AddonBinding --name policies --target west --disposition retain --dry-run" {
		t.Fatalf("%+v", run)
	}
}

// Proves: APPLY-2.
func TestUndeclaredOwnedStopsAfterDecision(t *testing.T) {
	c := &command{App: App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}}, options: options{context: "test"}}
	b := &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}, Dependencies: &api.Dependencies{Runs: map[string]api.Run{}}}
	run := func(name string) (*api.BindingPlan, plan.Step) {
		binding := &api.BindingPlan{BindingGoal: api.BindingGoal{BindingRef: "policies", TargetKind: api.OpenShiftCluster, TargetName: name}, Delivery: "direct"}
		return binding, plan.Step{ID: binding.ID() + "/deploy", Object: "AddonBinding/policies", Binding: binding, Target: "OpenShiftCluster/" + name, PackageDigest: "digest", Request: "approved"}
	}
	_, retained := run("retained")
	_, detaching := run("detaching")
	_, detached := run("detached")
	state := &engine.State{Records: map[string]engine.Record{}, Retired: map[string][]engine.Record{}}
	record := func(s plan.Step, outcome, disposition string) engine.Record {
		return engine.Record{Object: s.Object, Identity: s.ID, Creator: "apply", Outcome: outcome, Disposition: disposition, Request: s.Request, Recipe: &s, Commit: "base", Sources: map[string]string{"blueprint": "base"}}
	}
	state.Records[retained.ID] = record(retained, "done", "")
	state.Records[detaching.ID] = record(detaching, "retiring", "detach")
	state.Records["Machine/removed"] = engine.Record{Object: "Machine/removed", Creator: "apply", Outcome: "removed"}
	state.Records["Machine/kept"] = engine.Record{Object: "Machine/kept", Creator: "apply", Outcome: "done", Disposition: "retain"}
	state.Retired[detached.ID] = []engine.Record{record(detached, "detached", "detach")}
	c.undeclaredNotes(b, state)
	if len(c.notes) != 2 {
		t.Fatalf("%+v", c.notes)
	}
	c.notes = nil
	op := &engine.Operation{Command: "destroy", ID: "test", Plan: &plan.Plan{Steps: []plan.Step{{ID: retained.ID, Object: retained.Object, Binding: retained.Binding, Target: retained.Target, Action: "retain", Request: retained.Request}}}}
	retirement := engine.Retirement{Operation: op, State: state, Save: func(*engine.State) error { return nil }}
	preview, err := retirement.Preview(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = retirement.Execute(t.Context(), preview); err != nil {
		t.Fatal(err)
	}
	c.undeclaredNotes(b, state)
	if len(c.notes) != 1 || c.notes[0].Next != "bootwright destroy --context test --undeclared --kind AddonBinding --name policies --target detaching --disposition detach --dry-run" {
		t.Fatalf("retired or retained run reported, or the unfinished detach lost its command: %+v", c.notes)
	}
}
