package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: OUTPUT-33.
func TestFailedPlayDiagnosticPointsAtTheRawOutput(t *testing.T) {
	c := &command{}
	c.context = "lab"
	c.hints.raw = map[string]string{"Machine/m1": "bootwright logs --context lab --operation op-a --raw --step Machine/m1 --attempt 2"}
	d := c.stalledCheck(engine.CheckProgress{Step: "Machine/m1", Target: "Machine/m1", Code: "apply.pending-object", Cause: "task: Install packages failed on host managed"}, "failed")
	if d.Next != c.hints.raw["Machine/m1"] || d.Details["cause"] != "task: Install packages failed on host managed" ||
		!strings.Contains(d.Message, "the effect failed: task: Install packages") {
		t.Fatal(d)
	}
}

// Proves: STATE-80, OUTPUT-26, OUTPUT-29, OUTPUT-34, OUTPUT-37.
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
	logs := "bootwright logs --context lab --operation " + state.Last.ID
	if strings.Count(out.String(), logs) != 2 || strings.Count(out.String(), logs+" --follow\n") != 1 {
		t.Fatalf("missing live or final log command: %s", out.String())
	}
	for _, args := range [][]string{{"status"}, {"operation", "show", "--id", state.Last.ID}, {"apply", "--dry-run"}, {"apply", "--kind", "Machine", "--name", "absent", "--yes"}} {
		out.Reset()
		code := app.Run(t.Context(), append(args, "--context", "lab"))
		want := args[0] != "apply"
		if want && code != 0 || strings.Contains(out.String(), "bootwright logs") != want || want && !strings.Contains(out.String(), logs+"\n") {
			t.Fatalf("%v: %d %s", args, code, out.String())
		}
	}
	t.Run("follow only the named holder", func(t *testing.T) {
		lock, err := active.OperationLock()
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		for _, holder := range []string{state.Last.ID, "op-" + strings.Repeat("d", 32)} {
			active.NoteOperation(holder)
			out.Reset()
			if code := app.Run(t.Context(), []string{"operation", "show", "--id", state.Last.ID, "--context", "lab"}); code != 0 ||
				strings.Contains(out.String(), logs+" --follow") != (holder == state.Last.ID) {
				t.Fatal(code, out.String())
			}
		}
	})
	t.Run("failure", func(t *testing.T) { testFailureLogHints(t, app, active, state) })
	t.Run("discard an execution that changed nothing", func(t *testing.T) { testDiscardedOutput(t, active) })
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

	// Exercise the pinned commands after a subsequent execution has
	// changed the context's default operation.
	second := "apiVersion: bootwright.io/v1alpha1\n" + strings.Replace(docs["s.yaml"], "name: example", "name: second", 1)
	if err := os.WriteFile(filepath.Join(dir, "second.yaml"), []byte(second), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"git", "update", "--from-dir", dir}, {"apply"}} {
		out.Reset()
		if code := app.Run(t.Context(), append(args, "--context", "lab", "--yes")); code != 0 {
			t.Fatal(code, out.String())
		}
	}
	if strings.Contains(out.String(), logs) || !strings.Contains(out.String(), " --follow\n") {
		t.Fatal(out.String())
	}
	if events := run(0, "--operation", state.Last.ID, "--follow"); !strings.Contains(events, state.Last.ID) || strings.Contains(events, "Secret/second") {
		t.Fatal(events)
	}
	if old := run(0, "--operation", state.Last.ID, "--raw", "--step", step, "--attempt", "1"); old != text {
		t.Fatalf("original output changed: %q", old)
	}
}

// Proves: OUTPUT-26, OUTPUT-33, OUTPUT-37, STATE-80.
func testFailureLogHints(t *testing.T, app App, active workspace.Context, state *engine.State) {
	t.Helper()
	op := state.Last.ID
	step := "AddonBinding/service on Machine/node/setup"
	var path string
	for i := 0; i < 2; i++ {
		file, rel, err := active.OpenOutput(op, step)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.WriteString("retained fixture\n"); err != nil {
			t.Fatal(err)
		}
		file.Close()
		path = rel
	}
	rec := engine.Record{Operation: op, Output: path, Outcome: "unknown"}
	s := &engine.State{Last: state.Last, Records: map[string]engine.Record{step: rec, "Machine/wrong": rec}}
	base := "bootwright logs --context lab --operation " + op
	raw := base + " --raw --step '" + step + "' --attempt 2"
	var out, stderr bytes.Buffer
	app.Out, app.Err = &out, &stderr
	c := &command{App: app, options: options{context: active.Name, output: "text"}, path: "apply"}
	c.loadLogHints(active, s)
	c.finish(&reviewPlan{}, s, state.Last)
	p := &engine.CheckProgress{Step: step, Code: "apply.pending-object", Cause: "failed task"}
	if c.report(p) == 0 || strings.Count(stderr.String(), raw) != 1 || !strings.Contains(stderr.String(), base+"\n") ||
		strings.Contains(stderr.String(), "Machine/wrong") || strings.Contains(stderr.String(), "retained fixture") {
		t.Fatal(out.String(), stderr.String())
	}
	stderr.Reset()
	if code := c.report(context.Canceled); code != 130 || !strings.Contains(stderr.String(), base+"\n") || !strings.Contains(stderr.String(), raw) {
		t.Fatal(code, stderr.String())
	}
	p.Remedied, p.Next = true, "bootwright status --context <context>"
	stderr.Reset()
	c.report(p)
	if !strings.Contains(stderr.String(), raw) || !strings.Contains(stderr.String(), "bootwright status --context lab") {
		t.Fatal(stderr.String())
	}
	out.Reset()
	if code := app.Run(t.Context(), []string{"logs", "--context", "lab", "--operation", op, "--raw", "--step", step, "--attempt", "2"}); code != 0 || out.String() != "retained fixture\n" {
		t.Fatal(code, out.String(), stderr.String())
	}
	if err := os.Remove(active.OutputPath(path)); err != nil {
		t.Fatal(err)
	}
	c.loadLogHints(active, s)
	p.Remedied = false
	if d := c.stalledCheck(*p, "failed"); d.Next != base || len(c.hints.raw) != 0 {
		t.Fatalf("lost output must fall back to the operation, got %s", d.Next)
	}
}

// Proves: OUTPUT-34, STATE-79.
func testDiscardedOutput(t *testing.T, active workspace.Context) {
	t.Helper()
	open := retainOutput(active, "op-"+strings.Repeat("e", 32))
	ctx, finish := open(t.Context(), "Machine/quiet")
	if _, err := runner.OutputWriter(ctx).Write([]byte("observation\n")); err != nil {
		t.Fatal(err)
	}
	if kept := finish(false); kept != "" || finish(true) != "" {
		t.Fatal("a discarded execution kept", kept)
	}
	if attempts, err := active.Attempts("op-"+strings.Repeat("e", 32), "Machine/quiet"); err != nil || len(attempts) != 0 {
		t.Fatal(attempts, err)
	}
	ctx, finish = open(t.Context(), "Machine/loud")
	if _, err := runner.OutputWriter(ctx).Write([]byte("effect\n")); err != nil {
		t.Fatal(err)
	}
	if kept := finish(true); kept == "" || finish(false) != kept {
		t.Fatal("the first finish decides", kept)
	}
	if data, err := os.ReadFile(active.OutputPath(finish(true))); err != nil || string(data) != "effect\n" {
		t.Fatal(string(data), err)
	}
}
