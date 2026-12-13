package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace"
)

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
	after, err := active.Records()
	if err != nil || after.Revision != state.Revision || fixture.writes != 1 {
		t.Fatal("preview changed records or service", err)
	}
}
