package cli

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace"
)

func TestArtifactLifecycle(t *testing.T) {
	var out bytes.Buffer
	root := t.TempDir()
	app := App{Store: workspace.Store{Root: root, Account: "operator"}, Out: &out, Err: &out}
	file := filepath.Join(t.TempDir(), "image.iso")
	write := func(value string) {
		if err := os.WriteFile(file, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(code int, args ...string) string {
		t.Helper()
		out.Reset()
		if exit := app.Run(t.Context(), args); exit != code {
			t.Fatalf("%v: %d %s", args, exit, out.String())
		}
		return out.String()
	}
	write("first")
	add := []string{"catalog", "artifact", "add", "--name", "image.iso", "--from-file", file, "--yes"}
	run(0, append(add, "--dry-run")...)
	if _, err := os.Stat(filepath.Join(root, "catalog")); !os.IsNotExist(err) {
		t.Fatal("preview published content")
	}
	run(3, append(add, "--sha256", strings.Repeat("0", 64))...)
	run(0, add...)
	run(0, add...)
	write("second")
	run(3, add...)
	if !strings.Contains(run(0, "catalog", "artifact", "list"), "image.iso") {
		t.Fatal("missing artifact")
	}
	run(0, "catalog", "verify")
	// Proves: TRUST-17, CONTROLLER-21
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	data, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bin/client", "bin/sibling"} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	write(buf.String())
	pair := []string{"catalog", "artifact", "add", "--name", "openshift-clients-4.22.0", "--from-file", file, "--yes", "--format", "zip", "--member", "oc=bin/client", "--member", "kubectl=bin/sibling"}
	run(0, pair...)
	if text := run(0, "catalog", "artifact", "show", "--name", "openshift-clients-4.22.0"); !strings.Contains(text, "bin/sibling") {
		t.Fatal(text)
	}
	run(0, "catalog", "verify")
	del := []string{"catalog", "artifact", "delete", "--name", "image.iso"}
	run(0, append(del, "--dry-run")...)
	run(3, del...)
	run(0, append(del, "--yes")...)
	if strings.Contains(run(0, "catalog", "artifact", "list"), "image.iso") {
		t.Fatal("artifact retained")
	}
	if s := run(1, "catalog", "artifact", "add", "--name", "bad", "--from-url", "http://example.test/private?token=never-print", "--yes"); strings.Contains(s, "never-print") {
		t.Fatal("exposed URL")
	}
	export := []string{"catalog", "addon", "export", "--name", "openshift-release", "--version", "0.1.0", "--output-dir", filepath.Join(t.TempDir(), "openshift-release")}
	run(0, export...)
	run(2, export...)
	if _, err := os.Stat(filepath.Join(export[len(export)-1], "addon.yaml")); err != nil {
		t.Fatal(err)
	}
}
