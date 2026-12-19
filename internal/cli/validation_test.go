package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestIndependentDiagnostics(t *testing.T) {
	dir := t.TempDir()
	put := func(file, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file+".yaml"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"environment", "controller"} {
		data, err := os.ReadFile("../../examples/standalone/input-files/" + name + ".yaml")
		if err != nil {
			t.Fatal(err)
		}
		put(name, string(data))
	}
	var buf bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &buf, Err: &buf}
	for _, bad := range []bool{true, false} {
		for _, name := range []string{"east", "west"} {
			text := "apiVersion: bootwright.io/v1alpha1\nkind: NTPServer\nmetadata:\n  name: " + name + "\n\nspec:\n  managed:\n    machineRef: private-test-string\n    endpoints:\n      - name: clients\n        addressRef: ip\n"
			if bad {
				text += "  unsupported: private-test-string\n"
			}
			put(name, text)
		}
		buf.Reset()
		if status := app.Run(t.Context(), []string{"validate", "--from-dir", dir, "-o", "json"}); status != 3 {
			t.Fatal(buf.String())
		}
		var doc document
		if err := json.Unmarshal(buf.Bytes(), &doc); err != nil || len(doc.Diagnostics) != 2 || strings.Contains(buf.String(), "private-test-string") {
			t.Fatal(buf.String())
		}
		for i, d := range doc.Diagnostics {
			code := "input.unknown-reference"
			if bad {
				code = "input.invalid"
			}
			if d.Code != code || !strings.Contains(d.Message, []string{"east.yaml", "west.yaml"}[i]) || d.Details["line"] == nil || d.Details["field"] == nil {
				t.Fatal(d)
			}
		}
	}
}

func TestStalledCheckOutput(t *testing.T) {
	for _, output := range []string{"text", "json"} {
		var buf bytes.Buffer
		c := command{App: App{Out: &buf, Err: &buf}, options: options{output: output}, path: "apply"}
		stalled := &engine.CheckProgress{Code: "apply.pending-object", Step: "binding/step", Target: "OpenShiftCluster/site", Check: "Subscription", Last: "no verified result", Next: "Verify read access."}
		if c.report(stalled) == 0 {
			t.Fatal("success")
		}
		for _, s := range []string{stalled.Target, stalled.Check, stalled.Last, stalled.Next} {
			if !strings.Contains(buf.String(), s) {
				t.Fatal(buf.String())
			}
		}
	}
}

func TestGraphDiagnosticParity(t *testing.T) {
	ctx := t.Context()
	source, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range source.Files {
		switch f.Path() {
		case "addon-bindings/nmstate.yaml", "addon-bindings/cert-manager.yaml":
			data := bytes.Replace(f.Bytes(), []byte("catalogSource: redhat-operators"), []byte("catalogSource: true"), 1)
			data = bytes.Replace(data, []byte("      channel:"), []byte("      unexpected: private-test-string\n      channel:"), 1)
			source.Files[i] = desiredstate.NewSourceFile(f.Path(), data)
		}
	}
	// Each invalid declaration is reported once, independently of target count.
	checkGraphDiagnostics(t, source.Files, 4, func(d diagnostic) bool {
		field := d.Details["field"]
		return d.Code == "bindings.invalid" && (field == `spec.inputs.values["catalogSource"]` || field == `spec.inputs.values["unexpected"]`) && strings.Contains(d.Message, "addon-bindings/")
	})
}

func TestOverrideDiagnosticParity(t *testing.T) {
	src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range src.Files {
		if f.Path() == "addon-bindings/load-balancer.yaml" {
			data := bytes.Replace(f.Bytes(), []byte("          pools:"), []byte("          unexpected: private-test-string\n          pools:"), 1)
			src.Files[i] = desiredstate.NewSourceFile(f.Path(), data)
		}
	}
	checkGraphDiagnostics(t, src.Files, 1, func(d diagnostic) bool {
		return d.Code == "bindings.invalid" && d.Details["field"] == `spec.overrides[0].inputs.values["unexpected"]` && strings.Contains(d.Message, "load-balancer.yaml")
	})
}

func TestProviderDiagnosticParity(t *testing.T) {
	src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/blank-vm/input-files")
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range src.Files {
		data := bytes.Replace(f.Bytes(), []byte("providerRef: virtualization"), []byte("providerRef: private-test-string"), 1)
		data = bytes.Replace(data, []byte("- kubeconfig"), []byte("- wrong"), 1)
		src.Files[i] = desiredstate.NewSourceFile(f.Path(), data)
	}
	checkGraphDiagnostics(t, src.Files, 2, func(d diagnostic) bool {
		return d.Code == "input.unknown-reference" && d.Details["field"] == "spec.hardware.providerRef" ||
			d.Code == "secrets.invalid" && d.Details["field"] == "spec.kubevirt.kubeconfigRef"
	})
}

func TestCycleDiagnosticParity(t *testing.T) {
	src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range src.Files {
		if f.Path() == "addon-bindings/virtualization.yaml" {
			// Each workload host now depends on the hub that needs its VMs.
			data := append(f.Bytes(), []byte("\n  dependsOn:\n    allTargetRefs:\n      - cert-manager\n")...)
			src.Files[i] = desiredstate.NewSourceFile(f.Path(), data)
		}
	}
	checkGraphDiagnostics(t, src.Files, 0, func(d diagnostic) bool {
		return d.Code == "plan.cycle" && strings.Contains(d.Message, "MachineProvider/") && strings.Contains(d.Message, "AddonBinding/")
	})
}

func checkGraphDiagnostics(t *testing.T, files []desiredstate.SourceFile, count int, valid func(diagnostic) bool) {
	t.Helper()
	ctx := t.Context()
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	if _, err := app.Store.Init(ctx, "lab", files); err != nil {
		t.Fatal(err)
	}
	var expected []diagnostic
	for _, args := range [][]string{{"validate"}, {"apply", "--dry-run"}, {"diff"}} {
		out.Reset()
		status := app.Run(ctx, append(args, "--context", "lab", "-o", "json"))
		var doc document
		if status != 3 || json.Unmarshal(out.Bytes(), &doc) != nil || len(doc.Diagnostics) == 0 || count > 0 && len(doc.Diagnostics) != count || strings.Contains(out.String(), "private-test-string") {
			t.Fatal(args, status, out.String())
		}
		for _, d := range doc.Diagnostics {
			if d.Details["line"] == nil || !valid(d) {
				t.Fatal(d)
			}
		}
		if expected == nil {
			expected = doc.Diagnostics
		}
		if !reflect.DeepEqual(expected, doc.Diagnostics) {
			t.Fatal("inconsistent diagnostics", args, doc.Diagnostics)
		}
	}
}

// Proves: INPUT-9, INPUT-11, INPUT-14, OUTPUT-15, ENVIRONMENT-4
func TestLocatedInputDiagnostics(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"environment.yaml": "apiVersion: bootwright.io/v1alpha1\nkind: Environment\nmetadata:\n  name: lab\nspec:\n  domains:\n    base: example.test\n",
		"machine.yaml":     "apiVersion: bootwright.io/v1alpha1\nkind: Machine\nmetadata:\n  name: lab\nspec:\n  siteRef: nowhere\n  os:\n    provided: {}\n  access:\n    local: {}\n",
		"time.yaml":        "apiVersion: bootwright.io/v1alpha1\nkind: NTPServer\nmetadata:\n  name: clock\nspec:\n  managed:\n    machineRef: missing\n    endpoints:\n      - name: time\n        addressRef: time\n",
	}
	for file, body := range files {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = app.Store.Init(t.Context(), "lab", src.Files); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "yaml"} {
		for _, scope := range [][]string{{"--from-dir", dir}, {"--context", "lab"}} {
			out.Reset()
			if status := app.Run(t.Context(), append([]string{"validate", "-o", format}, scope...)); status != 3 {
				t.Fatal(out.String())
			}
			var wire struct {
				Diagnostics []struct {
					Code   string
					Next   []string
					Source struct {
						File, Field, Directory, Repository, Commit string
						Line, Column                               int
					}
				}
			}
			if err := yaml.Unmarshal(out.Bytes(), &wire); err != nil || len(wire.Diagnostics) != 2 {
				t.Fatal(err, out.String())
			}
			for _, d := range wire.Diagnostics {
				loc := d.Source
				if d.Code != "input.unknown-reference" || len(d.Next) == 0 || loc.Line == 0 || loc.Column == 0 || loc.File == "" || loc.Field == "" || scope[0] == "--from-dir" && loc.Directory != dir || scope[0] == "--context" && (loc.Commit == "" || loc.Repository != "blueprint") {
					t.Fatal(out.String())
				}
			}
		}
	}
}
