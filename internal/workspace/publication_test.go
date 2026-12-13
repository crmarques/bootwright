package workspace

import (
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

func TestProtectedTransfer(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	git, err := exec.CommandContext(ctx, "/usr/bin/git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "target.git")
	for _, args := range [][]string{{"init", "--bare", "--template=", "--initial-branch=main", dir}, {"-C", dir, "config", "http.receivepack", "true"}} {
		cmd := exec.CommandContext(ctx, "/usr/bin/git", args...)
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "HOME=/dev/null"}
		if err = cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	handler := cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(git)), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=/dev/null"}}
	var writes atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if user == "once" && (strings.HasSuffix(r.URL.Path, "/git-receive-pack") || r.URL.Query().Get("service") == "git-receive-pack") {
			user = "tester"
		}
		if !ok || user != "tester" || pass != "test-only" {
			w.WriteHeader(403)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
			if writes.Add(1) == 1 {
				handler.ServeHTTP(httptest.NewRecorder(), r)
				w.WriteHeader(503)
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	store := Store{Root: t.TempDir(), Account: "tester"}
	c, err := store.Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	head, err := c.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	remote := HTTPSRemote{URL: server.URL + "/target.git", Branch: "main", User: []byte("tester"), Password: []byte("test-only"), CA: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})}
	if err = c.Publish(ctx, remote, "", head); err != nil {
		t.Fatal(err)
	}
	t.Run("verify replacement reader", func(t *testing.T) {
		if err := c.VerifyReader(ctx, remote, head); err != nil {
			t.Fatal(err)
		}
		bad := remote
		bad.Password = []byte("wrong")
		if err := c.VerifyReader(ctx, bad, head); err == nil {
			t.Fatal("accepted wrong reader")
		}
		if err := c.VerifyReader(ctx, remote, strings.Repeat("1", 40)); err != Diverged {
			t.Fatal("accepted unexpected branch", err)
		}
		if value, err := c.Head(ctx); err != nil || value != head || writes.Load() != 1 {
			t.Fatal("verification changed history")
		}
		r := ReaderRepair{"GitRepository/target", "project", "previous", "login", "candidate"}
		if err := c.RepairReaders("test", []ReaderRepair{r}); err != nil {
			t.Fatal(err)
		}
		for _, field := range []struct{ identity, previous, want string }{{"project", "previous", "candidate"}, {"other", "previous", "previous"}, {"project", "rotated", "rotated"}} {
			if got, err := c.ReaderVersion("test", r.Object, field.identity, r.Secret, field.previous); err != nil || got != field.want {
				t.Fatal(got, err)
			}
		}
	})
	if err = c.Publish(ctx, remote, "", head); err != nil || writes.Load() != 1 {
		t.Fatal("lost reply caused duplicate push", err)
	}
	next, err := c.Update(ctx, head, []desiredstate.SourceFile{desiredstate.NewSourceFile("note", []byte("test"))}, "next")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("protected staging", func(t *testing.T) {
		proposal := c
		proposal.repository = t.TempDir()
		if _, err := proposal.git(ctx, nil, "init", "--bare", "--template=", "--initial-branch=main"); err != nil {
			t.Fatal(err)
		}
		if _, err := proposal.git(ctx, nil, "fetch", "--no-tags", "--no-write-fetch-head", "--", c.repository, head); err != nil {
			t.Fatal(err)
		}
		if _, err := proposal.git(ctx, nil, "update-ref", "HEAD", head, strings.Repeat("0", 40)); err != nil {
			t.Fatal(err)
		}
		if err := proposal.reserveCommit(ctx, head, next, c.repository); err != nil {
			t.Fatal(err)
		}
		before := writes.Load()
		stage := remote
		stage.Branch = StagingBranch(next)
		if err := proposal.Stage(ctx, remote, remote, next); err != nil {
			t.Fatal(err)
		}
		if tip, err := c.RemoteHead(ctx, stage); err != nil || tip != next {
			t.Fatal("staged tip", err)
		}
		if tip, err := c.RemoteHead(ctx, remote); err != nil || tip != head {
			t.Fatal("watched branch advanced", err)
		}
		if err := proposal.Stage(ctx, remote, remote, next); err != nil || writes.Load() != before+1 {
			t.Fatal("duplicate stage write", err)
		}
		if base, err := proposal.PublicationBase(ctx, next); err != nil || base != head {
			t.Fatal("staging consumed local proposal", err)
		}
		if err := c.Stage(ctx, stage, stage, next); err == nil {
			t.Fatal("staging equals watched branch")
		}
	})
	if err = c.Publish(ctx, remote, "", next); err != Diverged {
		t.Fatal("stale base accepted", err)
	}
	if err = c.Publish(ctx, remote, head, next); err != nil {
		t.Fatal(err)
	}
	if err = c.FastForward(ctx, next, head); err != Diverged {
		t.Fatal("rewind permitted")
	}
	tree, err := c.oid(ctx, nil, "rev-parse", head+"^{tree}")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Files(ctx, tree); err == nil {
		t.Fatal("accepted a tree as a commit")
	}
	mirror, err := store.Init(ctx, "mirror", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Build an independent copy with only the original published history.
	if _, err = mirror.git(ctx, nil, "fetch", "--no-tags", "--no-write-fetch-head", "--", c.repository, head); err != nil {
		t.Fatal(err)
	}
	if _, err = mirror.git(ctx, nil, "update-ref", "HEAD", head); err != nil {
		t.Fatal(err)
	}
	if err = mirror.reserveCommit(ctx, head, next, c.repository); err != nil {
		t.Fatal(err)
	}
	if hash, err := mirror.Head(ctx); err != nil || hash != head {
		t.Fatal("proposal moved published branch", err)
	}
	bad := remote
	bad.Password = []byte("denied")
	if err = mirror.Publish(ctx, bad, head, next); err == nil {
		t.Fatal("accepted denied publication")
	}
	if hash, err := mirror.Head(ctx); err != nil || hash != head {
		t.Fatal("refusal moved branch")
	}
	if err = mirror.Publish(ctx, remote, head, next); err != nil {
		t.Fatal("server acceptance failed", err)
	}
	if hash, err := mirror.Head(ctx); err != nil || hash != next {
		t.Fatal("lost confirmed publication")
	}
	if _, err = mirror.git(ctx, nil, "update-ref", "HEAD", head, next); err != nil {
		t.Fatal(err)
	}
	if _, err = mirror.PublicationBase(ctx, next); err == nil {
		t.Fatal("left proposal replayable")
	}
	before := writes.Load()
	if s, err := mirror.SyncBranch(ctx, remote, head, false); err != nil || s.Head != next || s.State != "in-sync" || writes.Load() != before {
		t.Fatal("sync", s, err)
	}
	if s, err := mirror.SyncBranch(ctx, remote, head, false); err != nil || s.State != "in-sync" || s.Head != next {
		t.Fatal("repeat", s, err)
	}
	local, err := mirror.Update(ctx, next, nil, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if s, err := mirror.SyncBranch(ctx, remote, head, false); err != nil || s.State != "ahead" || s.Head != local {
		t.Fatal("rewound local change", s, err)
	}
	other, err := c.Update(ctx, next, nil, "parallel")
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Publish(ctx, remote, next, other); err != nil {
		t.Fatal(err)
	}
	if s, err := mirror.SyncBranch(ctx, remote, head, false); err != Diverged || s.Head != local || s.State != "diverged" {
		t.Fatal("accepted fork", s, err)
	}
	if actual, err := mirror.Head(ctx); err != nil || actual != local {
		t.Fatal("changed copy on refusal")
	}
	imp, err := mirror.InspectImport(ctx, remote, next)
	if err != nil {
		t.Fatal(err)
	}
	defer imp.Close()
	if len(imp.Lost) != 1 || imp.Lost[0] != local || imp.Target != other || len(imp.Displaced) != 1 || imp.Displaced[0] != other {
		t.Fatal("wrong lost revision", imp)
	}
	if h, _ := mirror.Head(ctx); h != local {
		t.Fatal("import preview moved copy")
	}
	if err = mirror.ReplaceBranch(ctx, remote, remote, next, local); err != Diverged {
		t.Fatal("stale replacement lease accepted", err)
	}
	grant := remote
	grant.User = []byte("once")
	if err = mirror.ReplaceBranch(ctx, grant, remote, other, local); err != nil {
		t.Fatal(err)
	}
	if h, err := mirror.RemoteHead(ctx, remote); err != nil || h != local {
		t.Fatal("replacement not verified", h, err)
	}
	if err = c.ReplaceBranch(ctx, remote, remote, local, other); err != nil {
		t.Fatal(err)
	}
	if _, err = mirror.Import(ctx, imp, remote); err != nil {
		t.Fatal(err)
	}
	if _, err = mirror.Import(ctx, imp, remote); err != Diverged {
		t.Fatal("stale review accepted")
	}
	refs, err := mirror.branches(ctx)
	if err != nil || refs.Refs[historyRef(local)] != local || refs.Refs[refs.Branch] != other {
		t.Fatal("lost historical operation pin", err)
	}
	testOnlineBlueprint(t, c, remote, head, other, dir)
	t.Run("reconstruction", func(t *testing.T) { testGitReconstruction(t, c, remote, dir) })
	remote.Password = []byte("wrong")
	if _, err = c.RemoteHead(ctx, remote); err == nil {
		t.Fatal("denial treated as branch absence")
	}
}

func testOnlineBlueprint(t *testing.T, c Context, remote HTTPSRemote, original, server, dir string) {
	t.Helper()
	ctx := t.Context()
	// Simulate a controller that missed two merges.
	if _, err := c.git(ctx, nil, "update-ref", "HEAD", original, server); err != nil {
		t.Fatal(err)
	}
	propose := func() *BlueprintProposal {
		p, err := c.ProposeBlueprint(ctx, remote, original, []desiredstate.SourceFile{desiredstate.NewSourceFile("note", []byte("approved"))}, "day two")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)
		return p
	}
	p := propose()
	if p.Base != server || p.Target == server || propose().Target != p.Target {
		t.Fatal("proposal unstable or did not sync first")
	}
	if err := c.AcceptBlueprint(ctx, p, remote); err != Diverged {
		t.Fatal("advanced without acceptance", err)
	}
	denied := remote
	denied.Password = []byte("refused")
	if err := p.View.Publish(ctx, denied, server, p.Target); err == nil {
		t.Fatal("published without access")
	}
	if h, _ := c.Head(ctx); h != original {
		t.Fatal("changed copy on refusal")
	}
	if err := p.View.Publish(ctx, remote, server, p.Target); err != nil {
		t.Fatal(err)
	}
	if err := c.AcceptBlueprint(ctx, p, remote); err != nil {
		t.Fatal(err)
	}
	if h, _ := c.Head(ctx); h != p.Target {
		t.Fatal("accepted branch missing")
	}
	// A remote rewind to a common ancestor must not be classified as local edits.
	upstream := c
	upstream.repository = dir
	if _, err := upstream.git(ctx, nil, "update-ref", "HEAD", server, p.Target); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := c.SyncBranch(ctx, remote, original, false); err != Diverged {
			t.Fatal("accepted remote rewind", err)
		}
	}
	if _, err := c.ProposeBlueprint(ctx, remote, original, nil, ""); err != Diverged {
		t.Fatal("based edit on rewound server", err)
	}
}

func TestProtectionBarrier(t *testing.T) {
	store := Store{Root: t.TempDir()}
	owner := "ctx-" + strings.Repeat("1", 32)
	first, second := strings.Repeat("a", 64), strings.Repeat("b", 64)
	if err := store.ArmProtection(owner, "blueprint", "", first); err != nil {
		t.Fatal(err)
	}
	id, at, err := store.ProtectionBarrier(owner, "blueprint")
	if err != nil || id != first || at.IsZero() {
		t.Fatal(id, at, err)
	}
	if store.ArmProtection(owner, "blueprint", "", second) != Diverged || store.ArmProtection(owner, "blueprint", first, first) != Diverged {
		t.Fatal("accepted stale or reused grant")
	}
	if err := store.ArmProtection(owner, "blueprint", first, second); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.ProtectionBarrier(owner, "../outside"); err != Diverged {
		t.Fatal("unsafe repository name")
	}
}
