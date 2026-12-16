package cli

import (
	"bytes"
	"os"
	"path/filepath"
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

// Proves: STATE-8, STATE-12, MACHINES-60, MACHINES-65, INPUT-17.
func TestRootPolicyImport(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../examples/cloud-platform/input-files")); err != nil {
		t.Fatal(err)
	}
	app, out, run := deletionFixture(t)
	run(0, "context", "init", "--from-dir", dir, "--name", "lab", "--default", "--yes")
	edits := []struct{ cluster, name, old, replacement string }{
		{"ocp-east", "ocp-east-01", "    rootDisk:\n", "    rootDisk:\n      onInstall: overwrite\n"},
		{"ceph-stretch", "ceph-dc1-01", "      discover:\n        match:\n          maxSizeBytes: 960197124096", "      serialNumber: EXAMPLE-ROOT-01\n      sizeBytes: 960197124096\n      onInstall: overwrite"},
	}
	for _, e := range edits {
		path := filepath.Join(dir, "infra/machines", e.cluster, "machine-01.yaml")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		updated := bytes.Replace(data, []byte(e.old), []byte(e.replacement), 1)
		if err = os.WriteFile(path, updated, 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want bool) {
		t.Helper()
		for _, e := range edits {
			out.Reset()
			if app.Run(t.Context(), []string{"get", "--kind", "Machine", "--name", e.name, "-o", "yaml"}) != 0 || strings.Contains(out.String(), "onInstall: overwrite") != want {
				t.Fatal(out.String())
			}
		}
	}
	policies := func(want string, args ...string) {
		t.Helper()
		out.Reset()
		if app.Run(t.Context(), append([]string{"validate"}, args...)) != 0 || !strings.Contains(out.String(), want) {
			t.Fatalf("expected %s in validation: %s", want, out.String())
		}
	}
	const original = "0 overwrite, 12 requireBlank"
	const updated = "2 overwrite, 10 requireBlank"
	policies(updated, "--from-dir", dir)
	policies(original)
	check(false)
	run(0, "git", "update", "--from-dir", dir, "--dry-run")
	for _, e := range edits {
		if !strings.Contains(out.String(), "Machine/"+e.name+" (rootDisk.onInstall: overwrite)") {
			t.Fatal(out.String())
		}
	}
	policies(original)
	check(false)
	run(0, "git", "update", "--from-dir", dir, "--yes")
	policies(updated)
	check(true)
}
