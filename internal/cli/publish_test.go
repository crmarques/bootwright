package cli

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestPublishedBlueprintReview(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	git, err := exec.CommandContext(ctx, "/usr/bin/git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(root, "blueprint.git")
	for _, args := range [][]string{{"init", "--bare", "--template=", "--initial-branch=main", project}, {"-C", project, "config", "http.receivepack", "true"}} {
		cmd := exec.CommandContext(ctx, "/usr/bin/git", args...)
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "HOME=/dev/null"}
		if err = cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	backend := cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(git)), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=/dev/null"}}
	var calls, reads atomic.Int32
	var verifying, interrupt atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, pass, _ := r.BasicAuth()
		if pass != "test-editor" && (pass != "test-reader" || strings.HasSuffix(r.URL.Path, "/git-receive-pack")) {
			w.WriteHeader(403)
			return
		}
		if verifying.Load() {
			discovery := r.URL.Query().Get("service") == "git-upload-pack"
			if pass != "test-reader" || !discovery && !strings.HasSuffix(r.URL.Path, "/git-upload-pack") {
				t.Error("backup attempted a non-reader operation")
				w.WriteHeader(403)
				return
			}
			if discovery && reads.Add(1) > 1 && interrupt.Load() {
				w.WriteHeader(503)
				return
			}
		}
		backend.ServeHTTP(w, r)
	}))
	defer server.Close()
	input := t.TempDir()
	env, err := os.ReadFile("../../examples/standalone/input-files/environment.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(input, "environment.yaml"), env, 0600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"shared.yaml", "credentials.yaml", "infra-basic.yaml"} {
		raw, err := os.ReadFile("../../examples/delivery/transfer/" + file)
		if err != nil {
			t.Fatal(err)
		}
		content := strings.ReplaceAll(string(raw), "https://git.example.test", server.URL)
		content = strings.ReplaceAll(content, "platform/infra-basic", "blueprint")
		content = strings.ReplaceAll(content, "infra-basic", "blueprint")
		if err = os.WriteFile(filepath.Join(input, file), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "operator"}, Out: &out, Err: &out}
	run := func(want int, args ...string) string {
		t.Helper()
		out.Reset()
		got := app.Run(ctx, append(args, "-o", "json"))
		if got != want || strings.Contains(out.String(), "test-reader") || strings.Contains(out.String(), "test-editor") {
			t.Fatalf("%v exit %d %.800s", args, got, out.String())
		}
		return out.String()
	}
	run(0, "context", "init", "--name", "lab", "--from-dir", input, "--yes")
	run(0, "context", "use", "--name", "lab")
	c, err := app.Store.Open("lab")
	if err != nil {
		t.Fatal(err)
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	pins := map[string]string{}
	for ref, data := range map[string][]byte{"git-ca": cert, "controller-read": []byte("test-reader"), "controller-write": []byte("test-editor")} {
		spec := &api.SecretSpec{Type: "token"}
		if ref == "git-ca" {
			spec.Type = "caBundle"
		}
		pins[ref], err = c.Set(ref, spec, "", "", data, "", false)
		if err != nil {
			t.Fatal(err)
		}
	}
	head, err := c.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	remote := workspace.HTTPSRemote{URL: server.URL + "/blueprint.git", Branch: "main", User: []byte("oauth2"), Password: []byte("test-editor"), CA: cert}
	if err = c.Publish(ctx, remote, "", head); err != nil {
		t.Fatal(err)
	}
	r := engine.Record{Action: "publish", Object: "GitRepository/blueprint", Outcome: "done", Commit: head, Pins: pins, Receipts: []engine.Receipt{{Kind: "GitBranch", Name: remote.URL + "#main", UID: "42", Basis: head}}}
	if err = c.Save(&engine.State{Last: &engine.Operation{ID: "op-" + strings.Repeat("b", 32), Plan: &plan.Plan{}, Command: "apply", Commit: head, Commits: map[string]string{api.Blueprint: head}, Complete: true}, Records: map[string]engine.Record{r.Object: r}}); err != nil {
		t.Fatal(err)
	}
	backup := func(fail bool) workspace.Point {
		t.Helper()
		reads.Store(0)
		interrupt.Store(fail)
		verifying.Store(true)
		defer verifying.Store(false)
		app.In = strings.NewReader("test archive passphrase")
		run(0, "recovery", "backup", "--output-file", filepath.Join(t.TempDir(), "archive"))
		status, err := c.BackupStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return status.Point
	}
	if p := backup(false); p.GitOpsChecked.IsZero() || len(p.Gaps) != 0 || reads.Load() != 2 {
		t.Fatalf("backup did not verify the published revision, reads=%d gaps=%v", reads.Load(), p.Gaps)
	}
	if p := backup(true); !p.GitOpsChecked.IsZero() || len(p.Gaps) == 0 || reads.Load() < 2 {
		t.Fatal("lost the second read without a gap", p.Gaps)
	}
	file := filepath.Join(input, "infra-basic.yaml")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, append(raw, []byte("\n# day two\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	update := func(want int, flags ...string) string {
		t.Helper()
		return run(want, append([]string{"git", "update", "--from-dir", input}, flags...)...)
	}
	preview := update(0, "--dry-run")
	if !strings.Contains(preview, head) || preview != update(0, "--dry-run") {
		t.Fatal(preview)
	}
	if result := update(3, "--yes"); !strings.Contains(result, "git.review-required") {
		t.Fatal(result)
	}
	if h, _ := c.Head(ctx); h != head {
		t.Fatal("unreviewed change moved local copy")
	}
	before := calls.Load()
	update(0, "--local", "--yes")
	if calls.Load() != before {
		t.Fatal("local update contacted server")
	}
	local, err := c.Head(ctx)
	if err != nil || local == head {
		t.Fatal("local change lost")
	}
	run(0, "git", "publish", "--dry-run")
	run(3, "git", "publish", "--yes")
	if result := run(0, "git", "import", "--name", "blueprint", "--dry-run"); !strings.Contains(result, local) || !strings.Contains(result, "acceptanceId") {
		t.Fatal(result)
	}
	run(3, "git", "import", "--name", "blueprint", "--yes")
	if h, _ := c.Head(ctx); h != local {
		t.Fatal("lost local change without acceptance")
	}
	if err = c.Publish(ctx, remote, head, local); err != nil {
		t.Fatal(err)
	}
	if p := backup(false); !p.GitOpsChecked.IsZero() || len(p.Gaps) == 0 || reads.Load() != 1 {
		t.Fatal("treated an advanced branch as the verified checkpoint", p.Gaps)
	}
}

func TestDeleteOrphanedCopy(t *testing.T) {
	ctx := t.Context()
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "operator"}, Out: &out, Err: &out}
	if app.Run(ctx, []string{"context", "init", "--name", "lab", "--from-dir", "../../examples/standalone/input-files", "--yes"}) != 0 {
		t.Fatal(out.String())
	}
	c, err := app.Store.Open("lab")
	if err != nil {
		t.Fatal(err)
	}
	layer, _, err := c.Layer(ctx, "platform", "main")
	if err != nil {
		t.Fatal(err)
	}
	first, err := layer.InitLayer(ctx, "main", nil, "first")
	if err != nil {
		t.Fatal(err)
	}
	run := func(want int, options ...string) string {
		t.Helper()
		out.Reset()
		if code := app.Run(ctx, append([]string{"git", "delete", "--context", "lab", "--name", "platform", "-o", "json"}, options...)); code != want {
			t.Fatalf("exit %d %s", code, out.String())
		}
		var result struct{ Operation operationInfo }
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Operation.AcceptanceID
	}
	before := run(0, "--dry-run")
	if before == "" || !strings.Contains(out.String(), first) {
		t.Fatal(out.String())
	}
	run(3, "--yes")
	second, err := layer.Update(ctx, first, []desiredstate.SourceFile{desiredstate.NewSourceFile("readme", []byte("new"))}, "second")
	if err != nil {
		t.Fatal(err)
	}
	run(3, "--accept", before)
	after := run(0, "--dry-run")
	if after == before || !strings.Contains(out.String(), first) || !strings.Contains(out.String(), second) {
		t.Fatal(out.String())
	}
	run(0, "--accept", after)
	if _, ok, err := c.Layer(ctx, "platform", "main"); err != nil || ok {
		t.Fatal("copy still present", err)
	}
	if _, err := c.Head(ctx); err != nil {
		t.Fatal("lost blueprint", err)
	}
}
