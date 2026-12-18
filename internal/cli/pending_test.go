package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func admitted(ok bool) error {
	if ok {
		return nil
	}
	return errors.New("the recorded worker may still run")
}

// Proves: DESTROY-55, DESTROY-S12, APPLY-7, STATE-45, PLAN-73
func TestRemovalSupersedesUnfinishedApply(t *testing.T) {
	var out bytes.Buffer
	fixture := &timeFixture{t: t, failApply: true}
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: fixture, Out: &out, Err: &out}
	run := func(want int, args ...string) string {
		t.Helper()
		out.Reset()
		if code := app.Run(t.Context(), append(args, "-o", "json")); code != want {
			t.Fatalf("%v %d: %s", args, code, out.String())
		}
		var v struct{ Operation operationInfo }
		if err := json.Unmarshal(out.Bytes(), &v); err != nil {
			t.Fatal(err, out.String())
		}
		return v.Operation.AcceptanceID
	}
	run(0, "context", "init", "--name", "test", "--from-dir", "../../examples/standalone/input-files", "--yes")
	run(0, "context", "use", "--name", "test")
	run(1, "apply", "--yes")
	active, err := app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	state, err := active.Records()
	if err != nil || state.Last == nil || state.Last.Complete || state.Records["NTPServer/time"].Outcome != "unknown" || !state.Records["NTPServer/time"].StopRequired {
		t.Fatal("expected an unfinished apply with an unknown step", err)
	}
	failed := state.Last.ID
	out.Reset()
	// Proves: APPLY-27, APPLY-S13
	resume := "bootwright operation resume --context test --id " + failed + " --dry-run"
	if code := app.Run(t.Context(), []string{"preflight", "--observe", "-o", "json"}); code != 1 || !strings.Contains(out.String(), "apply.pending-object") || strings.Count(out.String(), resume) != 2 {
		t.Fatal("a preflight during an unfinished operation must name its resume preview", code, out.String())
	}
	out.Reset()
	if code := app.Run(t.Context(), []string{"preflight", "--observe", "--kind", "Machine", "--name", "controller", "-o", "json"}); code != 1 || !strings.Contains(out.String(), "apply.pending-object") || strings.Contains(out.String(), "apply.replan-required") || !strings.Contains(out.String(), resume) {
		t.Fatal("a scoped preflight during an unfinished operation must name its resume preview", code, out.String())
	}
	state.Last.Command = "destroy"
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := app.Run(t.Context(), []string{"preflight", "--observe", "-o", "json"}); code != 1 || !strings.Contains(out.String(), "apply.pending-object") || !strings.Contains(out.String(), "destroy") || !strings.Contains(out.String(), resume) {
		t.Fatal("a preflight during an unfinished destroy must name its resume preview", code, out.String())
	}
	if state, err = active.Records(); err != nil {
		t.Fatal(err)
	}
	state.Last.Command = "apply"
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	run(3, "apply", "--kind", "Machine", "--name", "controller", "--dry-run")
	if !strings.Contains(out.String(), "apply.replan-required") {
		t.Fatal(out.String())
	}
	if code := app.Run(t.Context(), []string{"destroy", "--kind", "NTPServer", "--name", "time", "--yes"}); code == 0 || !strings.Contains(out.String(), "safety.unknown-state") || !strings.Contains(out.String(), "bootwright operation resume --context test --id "+failed) {
		t.Fatal("destroyed an attempt without a stop proof", out.String())
	}
	run(0, "forget", "--kind", "NTPServer", "--name", "time", "--dry-run")
	if !strings.Contains(out.String(), failed) {
		t.Fatal("forget preview does not name the operation it supersedes", out.String())
	}
	app.reviewWorker = func(s plan.Step, r engine.Record) error { return admitted(s.ID == "NTPServer/time" && r.StopRequired) }
	id := run(0, "destroy", "--all", "--dry-run")
	if !strings.Contains(out.String(), failed) {
		t.Fatal(out.String())
	}
	if id == "" {
		run(0, "destroy", "--all", "--yes")
	} else {
		run(0, "destroy", "--all", "--accept", id)
	}
	state, err = active.Records()
	if err != nil || !state.Last.Complete || state.Last.Supersedes != failed || len(state.Records) != 0 || fixture.writes != 0 {
		t.Fatal("removal did not supersede the failed apply", err, state.Records)
	}
	run(3, "operation", "resume", "--id", failed, "--yes")
	if !strings.Contains(out.String(), "apply.superseded") || !strings.Contains(out.String(), state.Last.ID) {
		t.Fatal(out.String())
	}
	run(0, "operation", "list")
	if !strings.Contains(out.String(), `"supersededBy":"`+state.Last.ID+`"`) {
		t.Fatal(out.String())
	}
	id = run(0, "context", "delete", "--name", "test", "--dry-run")
	run(0, "context", "delete", "--name", "test", "--accept", id)
}

// PLAN-S11. Simulate interruption after confirmation but before completion.
func TestDiffHonorsPendingScope(t *testing.T) {
	var out bytes.Buffer
	fixture := &timeFixture{t: t}
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: fixture, Out: &out, Err: &out}
	run := func(args ...string) {
		t.Helper()
		out.Reset()
		if code := app.Run(t.Context(), args); code != 0 {
			t.Fatalf("%v: %s", args, out.String())
		}
	}
	run("context", "init", "--name", "test", "--from-dir", "../../examples/standalone/input-files", "--yes")
	run("context", "use", "--name", "test")
	run("context", "current")
	run("context", "show")
	run("maintenance", "status")
	for _, mode := range []string{"--offline", "--observe"} {
		run("preflight", mode, "--kind", "NTPServer", "--name", "time", "-o", "json")
		if mode == "--offline" && !strings.Contains(out.String(), `"status":"unverified"`) {
			t.Fatal("reported offline observations", out.String())
		}
		if !strings.Contains(out.String(), "NTPServer/time") || strings.Contains(out.String(), "acceptanceId") || fixture.writes != 0 {
			t.Fatal(out.String())
		}
	}
	run("apply", "--context", "test", "--kind", "NTPServer", "--name", "time", "--yes")
	active, err := app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	state, err := active.Records()
	if err != nil {
		t.Fatal(err)
	}
	state.Last.Complete = false
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	args := []string{"apply", "--context", "test", "--dry-run", "--kind", "Machine", "--name", "controller"}
	if app.Run(t.Context(), args) == 0 || !strings.Contains(out.String(), "apply.replan-required") {
		t.Fatal(out.String())
	}
	for _, args := range [][]string{{"diff", "--context", "test", "-o", "json"}, {"diff", "--context", "test", "--observe", "-o", "json"}} {
		run(args...)
		if !strings.Contains(out.String(), "NTPServer") {
			t.Fatal(out.String())
		}
	}
	id := state.Last.ID
	for _, verb := range []string{"list", "show", "resume", "replan"} {
		args := []string{"operation", verb, "-o", "json"}
		if verb != "list" {
			args = append(args, "--id", id)
		}
		if verb == "resume" || verb == "replan" {
			args = append(args, "--dry-run")
		}
		run(args...)
		if !strings.Contains(out.String(), "operation "+verb) || (verb == "list" || verb == "show") && !strings.Contains(out.String(), id) || verb != "list" && !strings.Contains(out.String(), "NTPServer") {
			t.Fatalf("%v: %s", args, out.String())
		}
	}
	for line, want := range map[string]int{"operation resume --id op-stale --yes": 3, "operation replan --id op-stale --yes": 3, "operation show --id ../records": 3, "maintenance resume --id bad --yes": 1, "maintenance cancel --id bad --yes": 1, "maintenance recover --id bad --yes": 1, "preflight": 3} {
		out.Reset()
		if app.Run(t.Context(), strings.Fields(line)) != want {
			t.Fatalf("%s: %s", line, out.String())
		}
	}
	after, err := active.Records()
	if err != nil || after.Revision != state.Revision || fixture.writes != 1 {
		t.Fatal("preview changed records or service", err)
	}
	run("operation", "resume", "--id", id, "--yes")
	after, err = active.Records()
	if err != nil || !after.Last.Complete || after.Last.Scope != state.Last.Scope || after.Last.ID == id || fixture.writes != 1 {
		t.Fatal("resume lost scope or repeated writes", err)
	}
}
