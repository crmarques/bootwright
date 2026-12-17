package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: CONTROLLER-36, CONTROLLER-37, CONTROLLER-S13
func TestControllerCheckSelection(t *testing.T) {
	approveExampleTools(t)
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
		if implicit != explicit || explicit.exit != 1 || strings.Contains(explicit.out, "podman") {
			t.Fatalf("%s selection mismatch: %+v / %+v", format, implicit, explicit)
		}
		for _, want := range []string{"cloud-platform", "openshift-install", "oc, kubectl", "context keyring", "controller prepare", "helm", "virtctl-", "catalog artifact add"} {
			if !strings.Contains(implicit.out, want) {
				t.Fatalf("missing %s in %s", want, implicit.out)
			}
		}
		if format == "json" && (!json.Valid([]byte(implicit.out)) || !strings.Contains(implicit.out, `"canPrepare":true`) || !strings.Contains(implicit.out, "controller.not-ready") || implicit.err != "") {
			t.Fatal(implicit)
		}
	}
	if got := run("json", "standalone"); got.exit != 0 || strings.Contains(got.out, "podman") || strings.Contains(got.out, "openshift-install") {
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

// Proves: CONTROLLER-19, CONTROLLER-23, CONTROLLER-37
func TestMissingRendererGuidance(t *testing.T) {
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range src.Files {
		data := f.Bytes()
		if bytes.Contains(data, []byte("\nkind: Environment\n")) {
			src.Files[i] = desiredstate.NewSourceFile(f.Path(), bytes.Replace(data, []byte("\nspec:\n"), []byte("\nspec:\n  buildTools:\n    kustomize: 5.7.2\n\n"), 1))
		}
	}
	if _, err = store.Init(t.Context(), "lab", src.Files); err != nil {
		t.Fatal(err)
	}
	if err = store.Use("lab"); err != nil {
		t.Fatal(err)
	}
	const want = "bootwright catalog artifact add --name kustomize-5.7.2"
	var out, stderr bytes.Buffer
	app := App{Store: store, Local: offlineRunner{}, Out: &out, Err: &stderr}
	for _, args := range []string{"git check --name blueprint", "apply --dry-run", "apply --dry-run -o json"} {
		out.Reset()
		stderr.Reset()
		code := app.Run(t.Context(), strings.Fields(args))
		result := strings.Join(strings.Fields(out.String()+stderr.String()), " ")
		if code != 1 || !strings.Contains(result, want) || !strings.Contains(result, "trust.content-unavailable") || strings.Contains(result, "/usr/bin/kustomize") {
			t.Errorf("%s: %d %.500s", args, code, result)
		}
	}
	var report controller.Check
	c := command{App: app}
	c.checkContext(t.Context(), &report)
	for _, item := range report.Items {
		if strings.Contains(item.Remedy, want) {
			return
		}
	}
	t.Errorf("missing check guidance: %+v", report.Failed())
}
