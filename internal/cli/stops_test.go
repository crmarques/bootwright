package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: STATE-90, OUTPUT-26
func TestOperationShowPrintsWhyEachStepStopped(t *testing.T) {
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	dir := t.TempDir()
	docs := map[string]string{"env.yaml": "kind: Environment\nmetadata:\n  name: lab\nspec:\n  domains:\n    base: example.test\n", "s.yaml": "kind: Secret\nmetadata:\n  name: example\nspec:\n  type: token\n  generate: {}\n"}
	for path, doc := range docs {
		if err := os.WriteFile(filepath.Join(dir, path), []byte("apiVersion: bootwright.io/v1alpha1\n"+doc), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"context", "init", "--name", "lab", "--from-dir", dir, "--yes"}, {"apply", "--context", "lab", "--yes"}} {
		if exit := app.Run(t.Context(), args); exit != 0 {
			t.Fatalf("%v: %d %s", args, exit, out.String())
		}
	}
	active, err := app.Store.Open("lab")
	if err != nil {
		t.Fatal(err)
	}
	state, err := active.Records()
	if err != nil || state.Last == nil {
		t.Fatal(err)
	}
	step := state.Last.Plan.Steps[0].ID
	delete(state.Records, step)
	state.Last.Complete = false
	state.Last.Stops = map[string]engine.Stop{step: {Outcome: "failed", Code: "secrets.login-refused", Check: "observation before the effect",
		Last: "The vendor refused the login of Secret/access.\x1b[2J", Next: "bootwright operation resume --context lab --id " + state.Last.ID}}
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := app.Run(t.Context(), []string{"operation", "show", "--context", "lab", "--id", state.Last.ID}); code != 0 {
		t.Fatal(code, out.String())
	}
	got := out.String()
	for _, want := range []string{"secrets.login-refused", "The vendor refused the login of Secret/access.\\u001b[2J", "bootwright operation resume --context lab --id " + state.Last.ID, "failed"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q lacks %q", got, want)
		}
	}
}

// Proves: STATE-79, STATE-80, STATE-90
func TestRawLogsReadTheOutputOfAStopBeforeTheEffect(t *testing.T) {
	step := "AddonBinding/patch on Machine/node/update"
	state := &engine.State{Records: map[string]engine.Record{step: {Operation: "op-old", Outcome: "done", Output: "operations/op-old/x/attempt-000001.output"}},
		Last: &engine.Operation{ID: "op-new", Stops: map[string]engine.Stop{step: {Outcome: "failed", Output: "operations/op-new/x/attempt-000002.output"}}}}
	if id, attempt := recordedOutput(state, step, 0); id != "op-new" || attempt != 2 {
		t.Fatal(id, attempt)
	}
	state.Records[step] = engine.Record{Operation: "op-new", Outcome: "unknown", Output: "operations/op-new/x/attempt-000003.output"}
	if id, attempt := recordedOutput(state, step, 0); id != "op-new" || attempt != 3 {
		t.Fatal("the effect attempt of the same operation wins", id, attempt)
	}
}
