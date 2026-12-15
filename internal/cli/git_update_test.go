package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: CLI-34, CLI-35, STATE-8, STATE-13, STATE-15, STATE-71
func TestGitUpdateTarget(t *testing.T) {
	ctx := t.Context()
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	run := func(want int, args ...string) string {
		t.Helper()
		out.Reset()
		if got := app.Run(ctx, args); got != want {
			t.Fatalf("%v exit %d: %s", args, got, out.String())
		}
		return out.String()
	}
	const input = "../../examples/standalone/input-files"
	run(0, "context", "init", "--name", "lab", "--from-dir", input, "--yes")
	active, err := app.Store.Open("lab")
	if err != nil {
		t.Fatal(err)
	}
	head, err := active.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wrong := []string{"git", "update", "--name", "lab", "--from-dir", input, "--yes"}
	for _, local := range [][]string{nil, {"--local"}} {
		if result := run(3, append(wrong, local...)...); !strings.Contains(result, "cli.no-context") || !strings.Contains(result, "--context") || !strings.Contains(result, "--name") {
			t.Errorf("no context: %s", result)
		}
	}
	run(0, "context", "use", "--name", "lab")
	for _, local := range [][]string{nil, {"--local"}} {
		if result := run(3, append(wrong, local...)...); !strings.Contains(result, "state.unknown-repository") || !strings.Contains(result, "git update --context lab") || strings.Contains(result, "--local") {
			t.Errorf("wrong target: %s", result)
		}
	}
	result := run(3, "git", "update", "--name", "absent", "--from-dir", "missing-directory", "--yes", "-o", "json")
	if !strings.Contains(result, "state.unknown-repository") || !strings.Contains(result, "git list --context lab") {
		t.Fatal(result)
	}
	if result := run(0, "git", "update", "--context", "lab", "--from-dir", input, "--yes"); !strings.Contains(result, "unchanged") {
		t.Fatal(result)
	}
	if after, err := active.Head(ctx); err != nil || after != head {
		t.Fatal("unexpected commit", after, err)
	}
}
