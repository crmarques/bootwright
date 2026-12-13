package driver

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	osuser "os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

type memory struct {
	id     int64
	grants map[string]map[string][]byte
}

func (m *memory) SaveNamespace(id int64) error                { m.id = id; return nil }
func (m *memory) Load(role string) (map[string][]byte, error) { return m.grants[role], nil }
func (m *memory) Save(role string, p map[string][]byte) error { m.grants[role] = p; return nil }

// Run only against a disposable instance created here. Never accept an
// endpoint or credentials from the operator.
func TestLocalGitea(t *testing.T) {
	bin := os.Getenv("BOOTWRIGHT_TEST_GITEA")
	if bin == "" {
		t.Skip("set BOOTWRIGHT_TEST_GITEA to the verified Gitea binary")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	dir := t.TempDir()
	account, err := osuser.Current()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	target, _ := url.Parse("http://" + addr)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(res *http.Response) error {
		t.Log(res.Request.Method, res.Request.URL.Path, res.StatusCode)
		return nil
	}
	front := httptest.NewTLSServer(proxy)
	defer front.Close()
	cfg := filepath.Join(dir, "app.ini")
	ini := fmt.Sprintf(`RUN_USER = %s
RUN_MODE = prod
[database]
DB_TYPE = sqlite3
PATH = %s/db
[server]
HTTP_ADDR = 127.0.0.1
HTTP_PORT = %s
ROOT_URL = %s/
DISABLE_SSH = true
[security]
INSTALL_LOCK = true
[service]
DISABLE_REGISTRATION = true
REQUIRE_SIGNIN_VIEW = true
[repository]
FORCE_PRIVATE = true
[actions]
ENABLED = false
[log]
LEVEL = Error
`, account.Username, dir, target.Port(), front.URL)
	if err := os.WriteFile(cfg, []byte(ini), 0600); err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, append([]string{"--work-path", dir, "--config", cfg}, args...)...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH"), "USER=" + account.Username, "GIT_CONFIG_NOSYSTEM=1"}
		return cmd
	}
	if err = command("migrate").Run(); err != nil {
		t.Fatal("migrate", err)
	}
	if err = command("admin", "user", "create", "--username", "operator", "--email", "operator@example.test", "--admin", "--random-password", "--must-change-password=false").Run(); err != nil {
		t.Fatal("enroll", err)
	}
	token, err := command("admin", "user", "generate-access-token", "--username", "operator", "--raw", "--scopes", "write:admin,write:organization,write:repository,read:user").Output()
	if err != nil {
		t.Fatal("token", err)
	}
	proc := command("web")
	if err = proc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { proc.Process.Kill(); proc.Wait() }()
	for i := 0; i < 100; i++ {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	c := gitserver.Config{URL: front.URL, Namespace: "platform", Token: strings.TrimSpace(string(token)), Marker: "local fixture", CA: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: front.Certificate().Raw})}
	store := &memory{grants: map[string]map[string][]byte{}}
	version := strings.Repeat("a", 64)
	s := New(c)
	if status, err := s.Reconcile(ctx, store, version, false); err != nil || status.Ready || store.id != 0 {
		t.Fatal("preflight", err)
	}
	if status, err := s.Reconcile(ctx, store, version, true); err != nil || !status.Ready || store.id == 0 {
		t.Fatal("bootstrap", err)
	}
	c.NamespaceID = store.id
	s = New(c)
	if status, err := s.Reconcile(ctx, store, version, false); err != nil || !status.Ready {
		t.Fatal("read back", err)
	}
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, c.CA, 0600); err != nil {
		t.Fatal(err)
	}
	git := func(parts map[string][]byte, args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_SSL_CAINFO=" + ca}
		if parts != nil {
			data := string(parts["username"]) + ":" + string(parts["password"])
			cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte(data)))
		}
		return cmd.Run()
	}
	if git(nil, "init", "-b", "main") != nil || git(nil, "-c", "user.email=fixture@example.test", "-c", "user.name=Fixture", "commit", "--allow-empty", "-m", "initial") != nil {
		t.Fatal("fixture repository")
	}
	var first map[string][]byte
	for _, name := range []string{"config", "layer"} {
		p := gitserver.Project{Path: "platform/" + name, Marker: "fixture " + name, Branch: "main", ReaderName: "bw-" + name}
		repo := s.Repository(p)
		if err := repo.Create(ctx); err != nil {
			t.Fatal("create", err)
		}
		st, err := repo.Inspect(ctx)
		if err != nil || !st.Protected || st.Project <= 0 {
			t.Fatal("observe", err)
		}
		id := fmt.Sprint(st.Project)
		var parts map[string][]byte
		if err = repo.IssueReader(ctx, id, func(out map[string][]byte) error { parts = out; parts["project"] = []byte(id); return nil }); err != nil {
			t.Fatal("reader", err)
		}
		if err = repo.CheckReader(ctx, parts); err != nil {
			t.Fatal("scope", err)
		}
		remote := front.URL + "/" + p.Path + ".git"
		if err := git(store.grants["writer"], "push", remote, "main"); err != nil {
			t.Fatal("publish", err)
		}
		for _, credentials := range []map[string][]byte{parts, store.grants["reader"]} {
			if git(credentials, "ls-remote", "--exit-code", remote, "refs/heads/main") != nil || git(credentials, "push", remote, "main:forbidden") == nil {
				t.Fatal("reader permissions")
			}
		}
		if first == nil {
			first = parts
		} else if git(first, "ls-remote", remote) == nil {
			t.Fatal("reader crossed projects")
		}
		if repo.IssueReader(ctx, id, nil) == nil {
			t.Fatal("issued twice")
		}
		p.Branch = "bootwright-stage-" + strings.Repeat("a", 40)
		if err = s.Repository(p).Protect(ctx, store.id, st.Project); err != nil {
			t.Fatal("stage", err)
		}
		if git(store.grants["writer"], "push", remote, "main:"+p.Branch) != nil {
			t.Fatal("publish stage")
		}
	}
	next := &memory{grants: map[string]map[string][]byte{}}
	if status, err := s.Reconcile(ctx, next, strings.Repeat("b", 64), true); err != nil || !status.Ready {
		t.Fatal("rotation", err)
	}
	for _, role := range []string{"reader", "writer"} {
		id, _ := strconv.ParseInt(string(store.grants[role]["id"]), 10, 64)
		if s.Retire(ctx, version, role, id+1) == nil {
			t.Fatal("retired wrong account")
		}
		for range 2 {
			if err := s.Retire(ctx, version, role, id); err != nil {
				t.Fatal("retire", err)
			}
		}
		remote := front.URL + "/platform/config.git"
		if git(store.grants[role], "ls-remote", remote) == nil || git(next.grants[role], "ls-remote", remote) != nil {
			t.Fatal("rotation did not isolate generations")
		}
	}
}
