package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: CONTROLLER-36, CONTROLLER-37, CONTROLLER-S13
func TestControllerCheckSelection(t *testing.T) {
	store := workspace.Store{Root: t.TempDir(), Account: "operator"}
	type result struct {
		exit     int
		out, err string
	}
	run := func(format, name string) result {
		t.Helper()
		var out, stderr bytes.Buffer
		c := command{path: "controller check", App: App{Store: store, Out: &out, Err: &stderr}}
		cmd, _, err := c.commands().Find([]string{"controller", "check"})
		if err != nil {
			t.Fatal(err)
		}
		args := []string{"-o", format}
		if name != "" {
			args = append(args, "--context", name)
		}
		if err = cmd.ParseFlags(args); err != nil {
			t.Fatal(err)
		}
		var report controller.Check
		report.Record("fixture", true, "", "")
		c.checkContext(t.Context(), &report)
		c.controllerReport(report)
		code := c.report(nil)
		return result{code, out.String(), stderr.String()}
	}
	if got := run("json", ""); got.exit != 0 || strings.Contains(got.out, "\"context\"") {
		t.Fatal(got)
	}
	for _, example := range []string{"standalone", "cloud-platform"} {
		src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/"+example+"/input-files")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.Init(t.Context(), example, src.Files); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Use("cloud-platform"); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"text", "json", "yaml"} {
		implicit := run(format, "")
		explicit := run(format, "cloud-platform")
		if implicit != explicit || explicit.exit != 1 {
			t.Fatalf("%s selection mismatch: %+v / %+v", format, implicit, explicit)
		}
		for _, want := range []string{"cloud-platform", "openshift-install", "oc, kubectl", "context keyring", "helm", "virtctl-", "catalog artifact add"} {
			if !strings.Contains(implicit.out, want) {
				t.Fatalf("missing %s in %s", want, implicit.out)
			}
		}
		if format == "json" && (!json.Valid([]byte(implicit.out)) || !strings.Contains(implicit.out, "controller.not-ready") || implicit.err != "") {
			t.Fatal(implicit)
		}
	}
	if got := run("json", "standalone"); !strings.Contains(got.out, "podman") || strings.Contains(got.out, "openshift-install") {
		t.Fatal(got)
	}
	if got := run("json", "absent"); got.exit != 1 || !strings.Contains(got.out, "context selection") || strings.Contains(got.out, "openshift-install") {
		t.Fatal(got)
	}
	if chosen, err := store.Open(""); err != nil || chosen.Name != "cloud-platform" {
		t.Fatal("changed current context", chosen, err)
	}
	if _, err := os.Stat(filepath.Join(store.Root, "clients")); !os.IsNotExist(err) {
		t.Fatal("published a cache entry")
	}
	if err := os.Rename(filepath.Join(store.Root, "contexts", "cloud-platform"), filepath.Join(store.Root, "contexts", "retired")); err != nil {
		t.Fatal(err)
	}
	if got := run("json", ""); got.exit != 1 || !strings.Contains(got.out, "context selection") {
		t.Fatal("stale selection passed", got)
	}
}
