package cli

import (
	"bytes"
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
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: STATE-77, STATE-S13, STATE-S17
func TestGitUpdateRefusesMovedBase(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	plain := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "/usr/bin/git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "HOME=/dev/null", "GIT_AUTHOR_NAME=peer", "GIT_AUTHOR_EMAIL=peer@localhost", "GIT_COMMITTER_NAME=peer", "GIT_COMMITTER_EMAIL=peer@localhost"}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	exe := plain(root, "--exec-path")
	project := filepath.Join(root, "blueprint.git")
	plain(root, "init", "--bare", "--template=", "--initial-branch=main", project)
	plain(project, "config", "http.receivepack", "true")
	backend := cgi.Handler{Path: filepath.Join(exe, "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=/dev/null"}}
	var calls, pushes atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if strings.HasSuffix(r.URL.Path, "/git-receive-pack") || r.URL.Query().Get("service") == "git-receive-pack" {
			pushes.Add(1)
		}
		if _, pass, _ := r.BasicAuth(); pass != "test-editor" && pass != "test-reader" {
			w.WriteHeader(403)
			return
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
		if got := app.Run(ctx, append(args, "-o", "json")); got != want {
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
		if pins[ref], err = c.Set(ref, spec, "", "", data, "", false); err != nil {
			t.Fatal(err)
		}
	}
	c1, err := c.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	remote := workspace.HTTPSRemote{URL: server.URL + "/blueprint.git", Branch: "main", User: []byte("oauth2"), Password: []byte("test-editor"), CA: cert}
	if err = c.Publish(ctx, remote, "", c1); err != nil {
		t.Fatal(err)
	}
	pushes.Store(0)
	r := engine.Record{Action: "publish", Object: "GitRepository/blueprint", Outcome: "done", Commit: c1, Pins: pins, Receipts: []engine.Receipt{{Kind: "GitBranch", Name: remote.URL + "#main", UID: "42", Basis: c1}}}
	if err = c.Save(&engine.State{Last: &engine.Operation{ID: "op-" + strings.Repeat("b", 32), Plan: &plan.Plan{}, Command: "apply", Commit: c1, Commits: map[string]string{api.Blueprint: c1}, Complete: true}, Records: map[string]engine.Record{r.Object: r}}); err != nil {
		t.Fatal(err)
	}
	drafts := t.TempDir()
	stale := filepath.Join(drafts, "stale")
	run(0, "git", "clone", "--name", "blueprint", "--output-dir", stale)
	first := filepath.Join(drafts, "first")
	run(0, "git", "clone", "--name", "blueprint", "--output-dir", first)
	peer := filepath.Join(root, "peer")
	plain(root, "clone", "--quiet", project, peer)
	merged := "\n# merged by a peer\n"
	shared, err := os.ReadFile(filepath.Join(peer, "shared.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(peer, "shared.yaml"), append(shared, merged...), 0600); err != nil {
		t.Fatal(err)
	}
	plain(peer, "commit", "--quiet", "-am", "peer change")
	plain(peer, "push", "--quiet", "origin", "main")
	c2 := plain(project, "rev-parse", "main")
	edit := func(dir string) {
		t.Helper()
		file := filepath.Join(dir, "infra-basic.yaml")
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, append(raw, "\n# day two\n"...), 0600); err != nil {
			t.Fatal(err)
		}
	}
	edit(stale)
	edit(first)
	update := func(want int, dir string, flags ...string) string {
		t.Helper()
		return run(want, append([]string{"git", "update", "--from-dir", dir}, flags...)...)
	}
	unchanged := func() {
		t.Helper()
		if h, _ := c.Head(ctx); h != c1 {
			t.Fatal("refused update moved the local copy")
		}
		if plain(project, "rev-parse", "main") != c2 || pushes.Load() != 0 {
			t.Fatal("refused update reached the server")
		}
	}
	for _, flags := range [][]string{{"--dry-run"}, {"--yes"}} {
		if result := update(3, stale, flags...); !strings.Contains(result, "state.base-moved") || !strings.Contains(result, "shared.yaml") || strings.Contains(result, "infra-basic.yaml") {
			t.Fatal(result)
		}
		unchanged()
	}
	if preview := update(0, stale, "--dry-run", "--base", c2); !strings.Contains(preview, c2) {
		t.Fatal(preview)
	}
	unchanged()
	for _, base := range []string{strings.Repeat("a", 40), "main~1", "-x"} {
		if result := update(2, stale, "--dry-run", "--base", base); !strings.Contains(result, "cli.usage") {
			t.Fatal(result)
		}
	}
	update(2, stale, "--local", "--base", c1, "--yes")
	unchanged()
	if err = os.WriteFile(filepath.Join(stale, "shared.yaml"), append(shared, merged...), 0600); err != nil {
		t.Fatal(err)
	}
	if preview := update(0, stale, "--dry-run"); !strings.Contains(preview, c2) || strings.Contains(preview, "base-moved") {
		t.Fatal(preview)
	}
	unchanged()
	fresh := filepath.Join(drafts, "fresh")
	run(0, "git", "sync", "--name", "blueprint", "--yes")
	run(0, "git", "clone", "--name", "blueprint", "--output-dir", fresh)
	edit(fresh)
	if preview := update(0, fresh, "--dry-run"); !strings.Contains(preview, c2) || !strings.Contains(preview, "infra-basic.yaml") {
		t.Fatal(preview)
	}
	for _, flags := range [][]string{{"--dry-run"}, {"--yes"}} {
		if result := update(3, drafts+"/./first/", flags...); !strings.Contains(result, "state.base-moved") || !strings.Contains(result, "shared.yaml") {
			t.Fatal(result)
		}
	}
	if plain(project, "rev-parse", "main") != c2 || pushes.Load() != 0 {
		t.Fatal("the base recorded for another folder let a stale folder revert the peer commit")
	}
	revert := filepath.Join(drafts, "revert")
	if err = os.CopyFS(revert, os.DirFS(stale)); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(revert, "shared.yaml"), shared, 0600); err != nil {
		t.Fatal(err)
	}
	if result := update(3, revert, "--dry-run"); !strings.Contains(result, "no base is recorded for this folder") {
		t.Fatal(result)
	}
	before := calls.Load()
	update(0, revert, "--local", "--yes")
	if calls.Load() != before {
		t.Fatal("local update contacted the server")
	}
	if h, _ := c.Head(ctx); h == c2 {
		t.Fatal("local update lost the folder")
	}
}
