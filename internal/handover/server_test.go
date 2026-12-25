package handover

import (
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/crmarques/bootwright/internal/fail"
)

const (
	readPassword  = "a-password that reads $HOME `id` %s\\n'\""
	writePassword = "a-password-that-writes"
)

// server is a real Git server over TLS on this machine, with one repository.
type server struct {
	t       *testing.T
	folder  string // of the repository
	web     *httptest.Server
	between func(r *http.Request) // before a request is answered
	cut     func(r *http.Request) bool
	after   func() // a request that was cut
	pushes  int
	watch   bool
	seen    []string // command lines and environments of all processes of this test, while it answers
}

func startServer(t *testing.T) *server {
	s := &server{t: t, folder: filepath.Join(t.TempDir(), "platform", "base.git")}
	s.git("", "init", "--quiet", "--bare", "--initial-branch=main", s.folder)
	s.git(s.folder, "config", "http.receivepack", "true")
	s.git(s.folder, "config", "receive.denyNonFastForwards", "true")
	path, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(path)), "git-http-backend"), Stderr: io.Discard,
		Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(filepath.Dir(s.folder)), "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=somebody", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}}
	s.web = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, _ := r.BasicAuth()
		pushes := strings.Contains(r.URL.String(), "git-receive-pack")
		if s.watch {
			s.look()
		}
		switch {
		case user == "" || user == "git" && password != readPassword || user == "writer" && password != writePassword:
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			http.Error(w, "HTTP Basic: Access denied", http.StatusUnauthorized)
			return
		case pushes && user != "writer":
			http.Error(w, "You are not allowed to push code to this project.", http.StatusForbidden)
			return
		}
		if s.between != nil {
			s.between(r)
		}
		if pushes && r.Method == http.MethodPost {
			s.pushes++
		}
		if s.cut != nil && s.cut(r) { // it does its work, and the answer is lost
			backend.ServeHTTP(httptest.NewRecorder(), r)
			if s.after != nil {
				s.after()
			}
			panic(http.ErrAbortHandler)
		}
		backend.ServeHTTP(w, r)
	}))
	s.web.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.web.StartTLS()
	t.Cleanup(s.web.Close)
	return s
}

// look notes what everybody on this host could see of the processes that this test started.
func (s *server) look() {
	parents, found := map[string]string{}, []string{}
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, name := range stats {
		data, _ := os.ReadFile(name)
		if _, rest, ok := strings.Cut(string(data), ") "); ok {
			pid := strings.Split(name, "/")[2]
			parents[pid] = strings.Fields(rest)[1]
			found = append(found, pid)
		}
	}
	for _, pid := range found {
		for up := parents[pid]; up != ""; up = parents[up] {
			if up != strconv.Itoa(os.Getpid()) {
				continue
			}
			for _, name := range []string{"cmdline", "environ"} {
				data, _ := os.ReadFile(filepath.Join("/proc", pid, name))
				s.seen = append(s.seen, string(data))
			}
		}
	}
}

func (s *server) git(folder string, args ...string) string {
	s.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Somebody", "GIT_AUTHOR_EMAIL=somebody@example.test",
		"GIT_COMMITTER_NAME=Somebody", "GIT_COMMITTER_EMAIL=somebody@example.test"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Errorf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (s *server) head() string {
	return s.git(s.folder, "for-each-ref", "--format=%(objectname)", "refs/heads/main")
}

// person commits a file on the server, as an operator does.
func (s *server) person(name, content string) {
	s.t.Helper()
	work := s.t.TempDir()
	s.git("", "clone", "--quiet", s.folder, work)
	if err := os.MkdirAll(filepath.Dir(filepath.Join(work, name)), 0o755); err != nil {
		s.t.Error(err)
	}
	if err := os.WriteFile(filepath.Join(work, name), []byte(content), 0o644); err != nil {
		s.t.Error(err)
	}
	s.git(work, "add", "--all")
	s.git(work, "commit", "--quiet", "--message", "a person")
	s.git(work, "push", "--quiet", "origin", "HEAD:main")
}

// files gives the content of the branch.
func (s *server) files() map[string]string {
	files := map[string]string{}
	for _, name := range strings.Fields(s.git(s.folder, "ls-tree", "-r", "--name-only", "main")) {
		files[name] = s.git(s.folder, "show", "main:"+name)
	}
	return files
}

func (s *server) repository() *Repository {
	folder := s.t.TempDir()
	login := func(user, password string) Login {
		file := filepath.Join(folder, user)
		if err := os.WriteFile(file, []byte(password), 0o600); err != nil {
			s.t.Fatal(err)
		}
		return Login{user, file}
	}
	return &Repository{Name: "base", URL: s.web.URL + "/platform/base.git", Branch: "main", Read: login("git", readPassword), Write: login("writer", writePassword),
		Trust: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.web.Certificate().Raw})}
}

// first is what the first push of the tests brings.
func first(known *[]string) Push {
	return Push{Context: "demo", Commit: "1111111111111111111111111111111111111111", Date: time.Unix(1700000000, 0), Runs: []string{"b on west", "a on west"},
		Base: fstest.MapFS{"README.md": {Data: []byte("mine")}, "tool.sh": {Data: []byte("#!/bin/sh"), Mode: 0o755}, "a/common/one/x.yaml": {Data: []byte("own: true")}},
		Parts: map[string]map[string][]byte{"a/common/one": {"a/common/one/x.yaml": []byte("own: true")},
			"a/clusters/west/one": {"a/clusters/west/one/kustomization.yaml": []byte("kind: Kustomization")}},
		Known: *known, Announce: func(commit string) error { *known = append(*known, commit); return nil }}
}

func wantCode(t *testing.T, err error, code string, words ...string) {
	t.Helper()
	if fail.Code(err) != code {
		t.Fatalf("got %v, want the code %s", err, code)
	}
	text := err.Error()
	for _, e := range fail.All(err) {
		text += strings.Join(e.Detail, "\n")
	}
	for _, word := range words {
		if !strings.Contains(text, word) {
			t.Errorf("%q does not say %q", text, word)
		}
	}
	if strings.Contains(text, "a-password") {
		t.Errorf("the error has a password: %s", text)
	}
}
