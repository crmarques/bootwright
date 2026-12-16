package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Count compiled drivers with an available runner, without contacting a host.
type offlineRunner struct{}

func (offlineRunner) Prepared(context.Context, string, any, func([]byte) error) ([]byte, error) {
	return nil, errors.New("native calls disabled")
}

func (offlineRunner) Local(context.Context, string, any) ([]byte, error) {
	return nil, errors.New("offline fixture")
}

func (offlineRunner) CephDaemons(context.Context, runner.SSH, string) ([]byte, error) {
	return nil, errors.New("offline fixture")
}
func (offlineRunner) Package(context.Context, runner.PackageJob) (map[string][]byte, error) {
	return nil, errors.New("offline fixture")
}

func TestLifecycle(t *testing.T) {
	var out bytes.Buffer
	app := App{Local: offlineRunner{}, Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	run := func(want int, args ...string) string {
		t.Helper()
		out.Reset()
		if code := app.Run(t.Context(), args); code != want {
			t.Fatalf("%v exit %d: %s", args, code, out.String())
		}
		return out.String()
	}
	for _, args := range [][]string{
		{"render", "effective"},
		{"apply", "--clusters", "east"},
		{"validate", "--file", "bad.yaml"},
		{"apply", "--kind", "Machine"},
		{"apply", "--with-bindings"},
		{"validate", "--from-dir", "one", "--from-dir", "two"},
		{"apply", "--name", "a", "--kind", "Machine", "-l", "foo"},
	} {
		run(2, args...)
	}
	dir := "../../examples/cloud-platform/input-files"
	if !json.Valid([]byte(run(0, "validate", "--from-dir", dir, "-o", "json"))) {
		t.Fatal("invalid JSON")
	}
	run(0, "context", "init", "--name", "lab", "--from-dir", dir, "--yes")
	run(0, "context", "use", "--name", "lab")
	run(0, "validate")
	// Proves: COMPATIBILITY-32, COMPATIBILITY-36, OUTPUT-5
	gitReport := run(1, "git", "check", "--name", "blueprint")
	if !strings.Contains(gitReport, "bootwright preflight --offline --context lab") || !strings.Contains(gitReport, "\n  Findings\n") || strings.Index(gitReport, "\n  Findings\n") > strings.Index(gitReport, "\n  Releases\n") {
		t.Fatalf("unexpected initial report: %.750s", gitReport)
	}
	// Check a real multi-repository graph with credentials deliberately absent.
	report := run(1, "preflight", "--offline", "-o", "json")
	if !strings.Contains(report, `"status":"blocked"`) || !strings.Contains(report, `"status":"unverified"`) || strings.Contains(report, "acceptanceId") {
		t.Fatal("offline readiness lost blockers or granted consent")
	}
	run(2, "apply", "--release-rebuild", "invalid", "--dry-run")
	initial := run(0, "apply", "--dry-run", "-o", "json")
	if !strings.Contains(initial, `"releaseTargets":`) {
		t.Fatal("missing release selection", initial[:min(180, len(initial))])
	}
	if !strings.Contains(initial, `"seedFiles":`) {
		t.Fatal("missing first seed proposal")
	}
	if c, err := app.Store.Open("lab"); err != nil {
		t.Fatal(err)
	} else if _, exists, err := c.Layer(t.Context(), "management", "main"); err != nil || exists {
		t.Fatal("dry-run created a layer", err)
	}
	layer := t.TempDir()
	if err := os.WriteFile(filepath.Join(layer, "README.md"), []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	run(3, "git", "update", "--name", "management", "--from-dir", layer, "--yes")
	run(0, "git", "update", "--name", "management", "--from-dir", layer, "--local", "--yes")
	run(0, "git", "list")
	var status struct {
		Result struct {
			Desired     map[string]struct{ Head string }
			Recoverable struct{ Due bool }
		}
	}
	if err := json.Unmarshal([]byte(run(0, "status", "-o", "json")), &status); err != nil || status.Result.Desired["management"].Head == "" || !status.Result.Recoverable.Due {
		t.Fatal("missing local layer or recovery status", err)
	}
	run(2, "git", "publish", "--name", "unknown", "--dry-run")
	run(2, "git", "import", "--dry-run")
	run(3, "git", "delete", "--name", "management", "--yes")
	run(3, "git", "import", "--name", "management", "--dry-run")
	if output := run(3, "git", "publish", "--name", "management", "--yes"); !strings.Contains(output, "git.server-required") {
		t.Fatal(output)
	}
	run(2, "git", "sync", "--name", "unknown", "--yes")
	run(2, "git", "sync", "--name", "management,management", "--yes")
	if s := run(0, "git", "sync", "--name", "management", "--yes", "-o", "json"); !strings.Contains(s, "not-published") {
		t.Fatal(s)
	}
	run(0, "git", "log", "--name", "management")
	dirOut := t.TempDir()
	for _, repo := range []string{"management", "blueprint"} {
		out := filepath.Join(dirOut, repo)
		if repo == "management" {
			if err := os.Mkdir(out, 0700); err != nil {
				t.Fatal(err)
			}
		}
		args := []string{"git", "clone", "--name", repo, "--output-dir", out}
		run(0, args...)
		run(2, args...)
		for _, command := range [][]string{{"status", "--porcelain"}, {"remote"}} {
			git := exec.CommandContext(t.Context(), "/usr/bin/git", command...)
			git.Dir = out
			git.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "HOME=/dev/null"}
			if result, err := git.Output(); err != nil || len(result) != 0 {
				t.Fatalf("%s checkout: %q %v", repo, result, err)
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(dirOut, "management", "README.md")); err != nil || string(data) != "one" {
		t.Fatal("lost file in layer clone")
	}
	for _, repo := range []string{"governance", "cluster-base", "management", "infra-basic", "platform"} {
		run(0, "git", "update", "--name", repo, "--from-dir", "../../examples/cloud-platform/gitops-repos/"+repo, "--local", "--yes")
	}
	copy, err := app.Store.Open("lab")
	if err != nil {
		t.Fatal(err)
	}
	head, err := copy.Head(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the complete publication and transfer plan after enrollment.
	if _, err := copy.Set("gitlab-owner-token", &api.SecretSpec{Type: "token"}, "", "", []byte("synthetic-owner"), "", false); err != nil {
		t.Fatal(err)
	}
	candidate := "blueprint=" + head
	run(2, "git", "check", "--candidate", "blueprint="+head[:12])
	run(2, "git", "check", "--candidate", candidate, "--candidate", candidate)
	run(2, "git", "check", "--name", "unknown")
	check := run(1, "git", "check", "--name", "management", "--candidate", candidate, "-o", "json")
	if !strings.Contains(check, `"blueprint":"candidate"`) || !strings.Contains(check, `"management":"local"`) || !strings.Contains(check, "compatibility.source-unknown") || strings.Contains(check, `"installed"`) {
		t.Fatal(check)
	}
	if now, err := copy.Head(t.Context()); err != nil || now != head {
		t.Fatal("check changed the local head")
	}
	if s := run(0, "apply", "--dry-run", "-o", "json"); !strings.Contains(s, `"differsFromSeed":true`) {
		t.Fatal("operator layer ignored")
	}
	run(0, "validate")
	if s := run(0, "apply", "--kind", "OpenShiftCluster", "--name", "ocp-east", "--dry-run"); strings.Contains(s, "publish") {
		t.Fatal("unauthorized publication")
	}
	if s := run(0, "apply", "--dry-run", "--kind", "OpenShiftCluster", "-l", "role in (workload,hub)", "--with-bindings"); !strings.Contains(s, "publish") {
		t.Fatal("missing publication")
	}
	var preview struct{ Result struct{ Plan reviewPlan } }
	if err := json.Unmarshal([]byte(run(0, "apply", "--dry-run", "-o", "json")), &preview); err != nil {
		t.Fatal(err)
	}
	missing := 0
	var steps []reviewStep
	for _, obj := range preview.Result.Plan.Objects {
		for _, s := range obj.Steps {
			if obj.Kind+"/"+obj.Name != s.Object || s.Decision == "" {
				t.Fatal("decision not tied to step")
			}
			steps = append(steps, s)
		}
	}
	gaps := map[string]int{}
	applications := 0
	for _, step := range steps {
		if app := step.Application; app != nil {
			if !app.Existing || len(app.Digest) != 64 || !strings.HasPrefix(app.Path, "argocd/clusters/") {
				t.Fatalf("unpinned application %v", app)
			}
			applications++
		}
		if step.Reason == "native verification unavailable" {
			missing++
			kind, _, _ := strings.Cut(step.Object, "/")
			gaps[kind+"/"+step.Action]++
		}
	}
	if missing != 0 {
		t.Fatalf("unbound cloud steps: %v", gaps)
	}
	if applications != 48 {
		t.Fatalf("expected 48 pinned Applications, found %d", applications)
	}
	t.Logf("cloud example has %d planned steps, %d without an executable driver", len(steps), missing)
	t.Logf("unbound by kind and action %v", gaps)
	// OUTPUT-13, OUTPUT-31. The missing inputs take precedence over the
	// blocked native checks. Both diagnoses must survive the preview.
	if got := run(3, "apply", "--yes"); !strings.Contains(got, "secrets.value-missing") || !strings.Contains(got, "ArtifactServer/artifact-server") {
		t.Fatal(got)
	}
	active, err := app.Store.Open("lab")
	if err != nil {
		t.Fatal(err)
	}
	state, err := active.Records()
	if err != nil || state.Last != nil || len(state.Records) != 0 {
		t.Fatal("blocked operation modified records")
	}
	run(0, "get", "--kind", "Machine", "-l", "role=missing")
	run(3, "get", "--kind", "Machine", "--name", "missing")
	draft := t.TempDir()
	if err := os.WriteFile(filepath.Join(draft, "bad.yaml"), []byte("bad: ["), 0600); err != nil {
		t.Fatal(err)
	}
	run(0, "git", "update", "--from-dir", draft, "--yes")
	run(3, "validate")
}

// Proves: OUTPUT-7, OUTPUT-32.
func TestApplyGeneratedSecret(t *testing.T) {
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &out}
	dir := t.TempDir()
	docs := map[string]string{"env.yaml": "kind: Environment\nmetadata:\n  name: lab\nspec:\n  domains:\n    base: example.test\n", "s.yaml": "kind: Secret\nmetadata:\n  name: example\nspec:\n  type: token\n  generate: {}\n"}
	for path, doc := range docs {
		if err := os.WriteFile(filepath.Join(dir, path), []byte("apiVersion: bootwright.io/v1alpha1\n"+doc), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"context", "init", "--name", "lab", "--from-dir", dir, "--yes"},
		{"apply", "--context", "lab", "--dry-run"},
		{"apply", "--context", "lab", "--yes"},
		{"apply", "--context", "lab", "--yes"},
		{"diff", "--context", "lab", "--exit-code"},
		{"status", "--context", "lab"},
		{"logs", "--context", "lab", "--follow"},
		{"get", "--kind", "Secret", "--context", "lab", "-o", "yaml"},
	} {
		if exit := app.Run(t.Context(), args); exit != 0 {
			t.Fatalf("%v: %d %s", args, exit, out.String())
		}
	}
	if !strings.Contains(out.String(), "[RUNNING]") || !strings.Contains(out.String(), "Apply Secret/example") || !strings.Contains(out.String(), "[DONE]") || strings.Contains(out.String(), "[UNKNOWN]") {
		t.Fatal("missing live apply progress", out.String())
	}
	c, err := app.Store.Open("lab")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := c.Keyring()
	if err != nil || len(ring["example"]) != 1 {
		t.Fatal("failed replay")
	}
	out.Reset()
	if app.Run(t.Context(), strings.Fields("secret describe --context lab --name example -o json")) != 0 || !strings.Contains(out.String(), ring.Current("example").ID) || strings.Contains(out.String(), "parts") || bytes.Contains(out.Bytes(), ring.Current("example").Parts["token"]) {
		t.Fatal("secret metadata not isolated")
	}
	if app.Run(t.Context(), strings.Fields("secret rotate --context lab --name example --yes")) == 0 {
		t.Fatal("ordinary token accepted for Git grant rotation")
	}
	for _, args := range [][]string{
		{"secret", "generate", "--context", "lab", "--name", "example", "--renew", "--yes"},
		{"apply", "--context", "lab", "--yes"},
		{"diff", "--context", "lab", "--exit-code"},
	} {
		if exit := app.Run(t.Context(), args); exit != 0 {
			t.Fatalf("%v: %d %s", args, exit, out.String())
		}
	}
	state, err := c.Records()
	if err != nil || state.Last.SecretVersions["example"] == ring.Current("example").ID {
		t.Fatal("renewed version not pinned", err)
	}
	if bytes.Contains(out.Bytes(), ring.Current("example").Parts["token"]) {
		t.Fatal("leaked value")
	}
}

func TestRevealProducedPart(t *testing.T) {
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "operator"}, Out: &out, Err: &out}
	value := []byte("synthetic private bytes\n")
	file := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(file, value, 0600); err != nil {
		t.Fatal(err)
	}
	run := func(code int, args ...string) {
		t.Helper()
		out.Reset()
		if exit := app.Run(t.Context(), args); exit != code || bytes.Contains(out.Bytes(), value) {
			t.Fatalf("unexpected output or exit %d", exit)
		}
	}
	run(0, "context", "init", "--name", "lab", "--from-dir", "../../examples/cloud-platform/input-files", "--yes")
	run(0, "context", "use", "--name", "lab")
	run(0, "secret", "set", "--of", "OpenShiftCluster/ocp-east", "--part", "kubeconfig", "--from-file", file, "--yes")
	run(0, "secret", "list", "--produced")
	target := file + ".out"
	show := []string{"secret", "reveal", "--of", "OpenShiftCluster/ocp-east", "--part", "kubeconfig", "--output-file", target}
	run(0, show...)
	run(3, show...)
	if data, err := os.ReadFile(target); err != nil || !bytes.Equal(value, data) {
		t.Fatal("wrong reveal", err)
	}
	audit, err := os.ReadFile(filepath.Join(app.Store.Root, "contexts", "lab", "reveals.log"))
	if err != nil || bytes.Contains(audit, bytes.TrimSpace(value)) || !bytes.Contains(audit, []byte("kubeconfig")) {
		t.Fatal("invalid audit", err)
	}
}

func TestEmptySelectorNote(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../examples/cloud-platform/input-files")); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "addon-bindings/platform-apps.yaml")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(p, bytes.ReplaceAll(b, []byte("role: workload"), []byte("role: absent")), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir()}, Out: &out, Err: &out}
	code := app.Run(t.Context(), []string{"validate", "--from-dir", dir, "-o", "json"})
	var doc document
	if json.Unmarshal(out.Bytes(), &doc) != nil || code != 0 || len(doc.Diagnostics) != 1 || doc.Diagnostics[0].Code != "objects.empty-selection" || doc.Diagnostics[0].Class != "note" || !strings.Contains(doc.Diagnostics[0].Message, "platform-apps") {
		t.Fatalf("status %d diagnostics %v", code, doc.Diagnostics)
	}
}
