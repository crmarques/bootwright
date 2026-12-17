package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: OUTPUT-33.
func TestFailedPlayDiagnosticPointsAtTheRawOutput(t *testing.T) {
	c := &command{}
	c.context = "lab"
	d := c.stalledCheck(engine.CheckProgress{Step: "Machine/m1", Target: "Machine/m1", Code: "apply.pending-object", Cause: "task: Install packages failed on host managed"}, "failed")
	if d.Next != "bootwright logs --context lab --raw --step Machine/m1" || d.Details["cause"] != "task: Install packages failed on host managed" ||
		!strings.Contains(d.Message, "the effect failed: task: Install packages") {
		t.Fatal(d)
	}
}

// Proves: STATE-80, OUTPUT-26, OUTPUT-29, OUTPUT-34.
func TestLogsRawPrintsTheRetainedOutput(t *testing.T) {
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
	var step string
	for id := range state.Records {
		step = id
	}
	file, _, err := active.OpenOutput(state.Last.ID, step)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString("# playbook fixture.yml started\nTASK [Install] \x1b[2J\nlent [redacted] end\n"); err != nil {
		t.Fatal(err)
	}
	file.Close()
	run := func(want int, args ...string) string {
		t.Helper()
		out.Reset()
		if exit := app.Run(t.Context(), append([]string{"logs", "--context", "lab"}, args...)); exit != want {
			t.Fatalf("%v: %d %s", args, exit, out.String())
		}
		return out.String()
	}
	text := run(0, "--raw", "--step", step)
	if text != "# playbook fixture.yml started\nTASK [Install] \\u001b[2J\nlent [redacted] end\n" {
		t.Fatalf("%q", text)
	}
	var doc struct {
		Result rawOutput `json:"result"`
	}
	if err = json.Unmarshal([]byte(run(0, "--raw", "--step", step, "--attempt", "1", "-o", "json")), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Result.Operation != state.Last.ID || doc.Result.Attempt != 1 || doc.Result.Step != step || !strings.Contains(doc.Result.Output, "\x1b[2J") ||
		!strings.HasSuffix(doc.Result.Path, "attempt-000001.output") {
		t.Fatal(doc.Result)
	}
	followed := strings.Split(strings.TrimSpace(run(0, "--raw", "--step", step, "--follow", "-o", "json")), "\n")
	if len(followed) != 4 || !strings.Contains(followed[1], `"line":"TASK [Install] \u001b[2J"`) {
		t.Fatal(followed)
	}
	if got := run(3, "--raw", "--step", "Secret/missing"); !strings.Contains(got, "state.no-output") {
		t.Fatal(got)
	}
	if got := run(3, "--raw", "--step", step, "--attempt", "2"); !strings.Contains(got, "state.no-output") {
		t.Fatal(got)
	}
	run(2, "--step", step)
	run(2, "--raw")
	run(2, "--raw", "--step", step, "--follow", "-o", "yaml")
}
