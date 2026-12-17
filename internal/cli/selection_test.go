package cli

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: CLI-19, CLI-20
func TestBatchSelectors(t *testing.T) {
	queue := (&command{}).commands().Commands()
	for len(queue) > 0 {
		cmd := queue[0]
		queue = append(queue[1:], cmd.Commands()...)
		path := commandPath(cmd)
		if !multipleNames(path) {
			continue
		}
		flag := cmd.Flags().Lookup("selector")
		if flag == nil || flag.Shorthand != "l" {
			t.Errorf("%s: missing selector", path)
			continue
		}
		for _, args := range [][]string{{"--selector="}, {"--name="}, {"--selector", "bad("}, {"-l", "group", "--name", "one"}} {
			want := 2
			if path == "machine exec" {
				args = append(args, "--", "uptime")
				want = 255
			}
			if code, _, _ := captureCLI(t, append(strings.Fields(path), args...)...); code != want {
				t.Errorf("%s %v: %d", path, args, code)
			}
		}
	}
}

// Proves: CLI-22, CLI-23, CLI-24
func TestResolveLabelBatch(t *testing.T) {
	var objects []api.Object
	for _, kind := range []api.Kind{api.Machine, api.GitRepository, api.Secret} {
		for _, name := range []string{"two", "one", "other"} {
			labels := map[string]string{"group": "blue"}
			if name == "other" {
				labels["group"] = "red"
			}
			objects = append(objects, api.Object{Kind: kind, Metadata: api.Metadata{Name: name, Labels: labels}})
		}
	}
	for _, kind := range []api.Kind{api.Machine, api.GitRepository, api.Secret} {
		names, err := labelNames(objects, kind, "group in (blue,green)", false)
		if err != nil || !slices.Equal(names, []string{"one", "two"}) {
			t.Fatal(names, err)
		}
		if _, err = labelNames(objects, kind, "missing", false); err == nil || err.Error() != "cli.empty-selection" {
			t.Fatal(err)
		}
		if names, err = labelNames(objects, kind, "missing", true); err != nil || len(names) > 0 {
			t.Fatal(names, err)
		}
	}
}

// Proves: CLI-19, CLI-22, CLI-23, DESTROY-2
func TestBatchSelectionDoesNotExpand(t *testing.T) {
	dir, _ := providedInputs(t, map[string]int{"node": 2222})
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	run := func(want string, args ...string) {
		t.Helper()
		out.Reset()
		code := app.Run(t.Context(), append(args, "-o", "json"))
		if want == "" && code != 0 || want != "" && (code == 0 || !strings.Contains(out.String(), want)) {
			t.Fatalf("%v: %d %s", args, code, out.String())
		}
	}
	run("", "context", "init", "--from-dir", dir, "--name", "test", "--default", "--yes")
	for _, line := range []string{"machine check", "machine bmc info", "git check", "preflight --kind Machine"} {
		run("", append(strings.Fields(line), "-l", "missing")...)
	}
	for _, line := range []string{"machine power stop", "machine bmc restart", "machine media eject", "machine discover", "git sync", "git publish", "secret generate", "destroy --kind Machine", "forget --kind Machine"} {
		run("cli.empty-selection", append(strings.Fields(line), "--selector", "missing", "--dry-run")...)
	}
	run("cli.usage", "destroy", "--undeclared", "--kind", "Machine", "-l", "group")
	run("machines.power-refused", "machine", "power", "stop", "-l", "group=test", "--dry-run")
}
