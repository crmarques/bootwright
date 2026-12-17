// Package gitlabtest serves the GitLab REST calls that the GitLab driver makes.
// It keeps a single group, one project and the issued grants in memory, and it
// lets a test inject the failures that the driver must survive.
package gitlabtest

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

type object = map[string]any

// Lab is the fake server. Set the injection fields before a call and read
// the counters after it returns. State holds the project, its protection and
// the reader token that the server has recorded.
type Lab struct {
	Marker                                                                 string
	FailWriter                                                             bool
	mu                                                                     sync.Mutex
	Issued, ReaderChecks, Writes                                           int
	FailClose, RefuseDeploy, BadScope, NoGroup, Foreign, Force, Admin, Bot bool
	RevokedReader, DropReader, ServerError                                 bool
	State                                                                  gitserver.State
	Grants                                                                 []map[string]any
}

func branchDefaults() object {
	levels := []object{{"access_level": 40}}
	return object{"allowed_to_push": levels, "allowed_to_merge": levels, "allow_force_push": false, "developer_can_initial_push": false}
}

func same(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// Project is the repository path that the fake serves.
const Project = "platform/project"

// Start serves the Lab over TLS until the test ends. The returned Config
// holds the owner token, the group ID and the certificate that signs the server.
func (f *Lab) Start(t *testing.T) gitserver.Config {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(f.serve(t)))
	t.Cleanup(srv.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	return gitserver.Config{URL: srv.URL, Namespace: "platform", Token: "owner-secret", CA: ca, NamespaceID: 2, Marker: "marker"}
}

func (f *Lab) serve(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/api/v4")
		token := r.Header.Get("PRIVATE-TOKEN")
		if r.URL.RawQuery != "" && strings.Contains(r.URL.RawQuery, "owner-secret") {
			t.Error("leaked owner token")
		}
		send := func(v any) {
			if err := json.NewEncoder(w).Encode(v); err != nil {
				t.Error(err)
			}
		}
		decode := func() object {
			var b object
			if json.NewDecoder(r.Body).Decode(&b) != nil {
				t.Error("bad body")
			}
			return b
		}
		if f.ServerError {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Method != "GET" {
			f.Writes++
		}
		if r.Method == "GET" && path == "/"+Project+".git/info/refs" {
			f.ReaderChecks++
			if f.DropReader {
				panic(http.ErrAbortHandler)
			}
			user, password, ok := r.BasicAuth()
			if token != "" || r.URL.Query().Get("service") != "git-upload-pack" || !ok || user != "reader" || password != "fixture-deploy" || f.RevokedReader {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			return
		}
		if r.Method == "POST" && path == "/projects" {
			body := decode()
			if token != "test-grant" || body["namespace_id"] != float64(2) || body["path"] != "project" || body["visibility"] != "private" || body["initialize_with_readme"] != false || body["default_branch"] != nil {
				t.Error("invalid project initialization")
			}
			f.State.Project = 15
			send(object{"id": 15, "path_with_namespace": Project, "visibility": "private"})
			return
		}
		if r.Method == "POST" && path == "/projects/15/protected_branches" {
			b := decode()
			if token != "test-grant" || b["name"] != "main" || b["allow_force_push"] != false || b["push_access_level"] != float64(40) || b["merge_access_level"] != float64(40) {
				t.Error("invalid policy")
			}
			f.State.Protected = true
			levels := []object{{"access_level": 40}}
			send(object{"name": "main", "push_access_levels": levels, "merge_access_levels": levels, "allow_force_push": false})
			return
		}
		if r.Method == "POST" && path == "/projects/15/deploy_tokens" {
			if token != "test-grant" || f.State.Pending != 1 || f.State.ReaderID != 0 {
				t.Error("unscoped or repeated issuance")
			}
			if f.RefuseDeploy {
				w.WriteHeader(403)
				return
			}
			body := decode()
			if body["name"] != "fixture" || fmt.Sprint(body["scopes"]) != "[read_repository]" {
				t.Error("deploy token scope")
			}
			f.State.ReaderID = 99
			f.State.ReaderExpires = time.Now().UTC().Add(time.Hour).Truncate(time.Second)
			send(object{"id": 99, "name": "fixture", "username": "reader", "token": "fixture-deploy", "expires_at": f.State.ReaderExpires, "scopes": []string{"read_repository"}})
			return
		}
		if token != "owner-secret" {
			t.Error("invalid owner authentication")
			w.WriteHeader(403)
			return
		}
		group := object{"id": 2, "full_path": "platform", "description": "marker", "visibility": "private", "project_creation_level": "maintainer", "default_branch_protection_defaults": branchDefaults()}
		if f.Marker != "" {
			group["description"] = f.Marker
		}
		if f.Foreign {
			group["description"] = "unrelated"
		}
		if rest, ok := strings.CutPrefix(path, "/groups/2/access_tokens/"); ok && r.Method == "DELETE" && rest != "55" {
			for i, grant := range f.Grants {
				if rest == fmt.Sprint(grant["id"]) {
					f.Grants = append(f.Grants[:i], f.Grants[i+1:]...)
					w.WriteHeader(204)
					return
				}
			}
			t.Error("duplicate grant retirement")
			w.WriteHeader(404)
			return
		}
		switch r.Method + " " + path {
		case "GET /user":
			send(object{"id": 42, "username": "owner", "state": "active", "is_admin": f.Admin, "bot": f.Bot})
		case "GET /personal_access_tokens/self":
			send(object{"id": 45, "active": true, "user_id": 42, "scopes": []string{"api"}, "expires_at": time.Now().UTC().Add(48 * time.Hour).Format(time.DateOnly)})
		case "GET /groups/platform":
			if f.NoGroup {
				w.WriteHeader(404)
				return
			}
			send(group)
		case "POST /groups":
			b := decode()
			if !f.NoGroup || b["visibility"] != "private" || b["path"] != "platform" || b["description"] != group["description"] || !same(b["default_branch_protection_defaults"], branchDefaults()) {
				t.Error("unverified group creation")
			}
			f.NoGroup = false
			send(group)
		case "GET /groups/2/members/42":
			send(object{"id": 42, "access_level": 50, "state": "active"})
		case "GET /groups/2/access_tokens":
			out := append([]object{}, f.Grants...)
			if f.State.Pending > 0 {
				out = append(out, object{"id": 55, "active": true, "name": "temporary", "scopes": []string{"api"}, "access_level": 40, "expires_at": time.Now().UTC().Add(24 * time.Hour).Format(time.DateOnly)})
			}
			send(out)
		case "POST /groups/2/access_tokens":
			b := decode()
			if f.FailWriter && fmt.Sprint(b["scopes"]) == "[write_repository]" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			f.Issued++
			b["active"] = true
			if b["name"] == "temporary" {
				if f.State.Pending != 0 || fmt.Sprint(b["scopes"]) != "[api]" || b["access_level"] != float64(40) {
					t.Error("invalid temporary grant")
				}
				f.State.Pending = 1
				b["token"] = "test-grant"
				b["id"] = 55
			} else {
				b["id"] = 100 + f.Issued
				if f.BadScope {
					b["scopes"] = []string{"api"}
				}
				f.Grants = append(f.Grants, b)
				b["token"] = fmt.Sprint("private-", f.Issued)
			}
			send(b)
			delete(b, "token")
		case "DELETE /groups/2/access_tokens/55":
			if f.FailClose {
				w.WriteHeader(403)
				return
			}
			f.State.Pending = 0
			w.WriteHeader(204)
		case "GET /projects/platform/project":
			if f.State.Project == 0 {
				w.WriteHeader(404)
				return
			}
			send(object{"id": f.State.Project, "path_with_namespace": Project, "namespace": object{"id": 2}, "visibility": "private", "description": "mark", "archived": false})
		case "GET /projects/15/protected_branches":
			if !f.State.Protected {
				send([]object{})
				return
			}
			levels := []object{{"access_level": 40}}
			send([]object{{"name": "main", "push_access_levels": levels, "merge_access_levels": levels, "allow_force_push": f.Force}})
		case "GET /projects/15/deploy_tokens":
			if f.State.ReaderID == 0 {
				send([]object{})
				return
			}
			send([]object{{"id": f.State.ReaderID, "name": "fixture", "expires_at": f.State.ReaderExpires, "scopes": []string{"read_repository"}}})
		default:
			t.Errorf("unexpected API call %s %s", r.Method, path)
			w.WriteHeader(404)
		}
	}
}
