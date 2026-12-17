package driver

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
	"github.com/crmarques/bootwright/addons/gitserver/gitservertest"
)

// giteaFake keeps one organization, its teams and users, and one repository.
type giteaFake struct {
	mu        sync.Mutex
	t         *testing.T
	org       object
	teams     []object
	users     map[string]object
	passwords map[string]string
	members   map[string]bool
	repo      object
	teamRepos map[string]bool
	policy    []object
	collab    map[string]bool
	writes    int
	outage    bool
	failing   bool
	next      int
}

func (f *giteaFake) id() int {
	f.next++
	return 100 + f.next
}

func (f *giteaFake) Writes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes
}
func (f *giteaFake) RevokeReader() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for name, u := range f.users {
		if name == "fixture" {
			u["prohibit_login"] = true
		}
	}
}
func (f *giteaFake) Outage(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outage = on
}
func (f *giteaFake) ServerError(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failing = on
}
func (f *giteaFake) StrandPending() bool { return false }

func (f *giteaFake) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	send := func(v any) {
		if err := json.NewEncoder(w).Encode(v); err != nil {
			f.t.Error(err)
		}
	}
	body := func() object {
		var b object
		if json.NewDecoder(r.Body).Decode(&b) != nil {
			f.t.Error("bad body")
		}
		return b
	}
	page := func(items []object) {
		if r.URL.Query().Get("page") == "1" {
			send(items)
		} else {
			send([]object{})
		}
	}
	if f.failing {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if r.Method != "GET" {
		f.writes++
	}
	if name, password, ok := r.BasicAuth(); ok {
		if f.outage {
			panic(http.ErrAbortHandler)
		}
		u := f.users[name]
		if path != "/user/repos" || u == nil || u["prohibit_login"] == true || f.passwords[name] != password {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.collab[name] && r.URL.Query().Get("page") == "1" {
			repo := object{"id": f.repo["id"], "full_name": f.repo["full_name"], "permissions": object{"pull": true, "push": false, "admin": false}}
			send([]object{repo})
		} else {
			send([]object{})
		}
		return
	}
	if r.Header.Get("Authorization") != "token owner" {
		f.t.Error("invalid owner authentication")
		w.WriteHeader(http.StatusForbidden)
		return
	}
	repoPath := "/repos/platform/project"
	switch r.Method + " " + path {
	case "GET /user":
		send(object{"id": 4, "login": "operator", "is_admin": true, "active": true})
		return
	case "GET /orgs/platform":
		if f.org == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		send(f.org)
		return
	case "POST /orgs":
		b := body()
		f.org = object{"id": f.id(), "username": b["username"], "visibility": b["visibility"], "description": b["description"]}
		send(f.org)
		return
	case "GET /users/operator/orgs/platform/permissions":
		send(object{"is_owner": true})
		return
	case "GET /orgs/platform/teams":
		page(f.teams)
		return
	case "POST /orgs/platform/teams":
		b := body()
		team := object{"id": f.id(), "name": b["name"], "description": b["description"], "includes_all_repositories": false, "can_create_org_repo": false, "units_map": b["units_map"]}
		f.teams = append(f.teams, team)
		send(team)
		return
	case "POST /admin/users":
		b := body()
		name := b["username"].(string)
		f.users[name] = object{"id": f.id(), "login": name, "is_admin": false, "active": true, "restricted": true, "prohibit_login": false, "created": time.Now().UTC().Add(-time.Hour).Truncate(time.Second)}
		f.passwords[name] = b["password"].(string)
		send(f.users[name])
		return
	case "POST /orgs/platform/repos":
		b := body()
		f.repo = object{"id": f.id(), "full_name": "platform/" + b["name"].(string), "owner": object{"id": f.org["id"]}, "private": true, "archived": false, "description": b["description"]}
		send(f.repo)
		return
	case "GET " + repoPath:
		if f.repo == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		send(f.repo)
		return
	case "GET " + repoPath + "/branch_protections":
		send(f.policy)
		return
	case "POST " + repoPath + "/branch_protections":
		b := body()
		f.policy = append(f.policy, b)
		send(b)
		return
	}
	if name, ok := strings.CutPrefix(path, "/admin/users/"); ok && r.Method == "PATCH" {
		for k, v := range body() {
			f.users[name][k] = v
		}
		w.WriteHeader(http.StatusOK)
		send(f.users[name])
		return
	}
	if name, ok := strings.CutPrefix(path, "/users/"); ok && r.Method == "GET" {
		if u, found := f.users[name]; found {
			send(u)
		} else {
			w.WriteHeader(http.StatusNotFound)
		}
		return
	}
	if rest, ok := strings.CutPrefix(path, "/teams/"); ok {
		if i := strings.Index(rest, "/members/"); i >= 0 {
			name := rest[i+len("/members/"):]
			switch {
			case r.Method == "PUT":
				f.members[rest] = true
				w.WriteHeader(http.StatusNoContent)
			case f.members[rest]:
				send(f.users[name])
			default:
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		if strings.HasSuffix(rest, repoPath) {
			switch {
			case r.Method == "PUT":
				f.teamRepos[rest] = true
				w.WriteHeader(http.StatusNoContent)
			case f.teamRepos[rest]:
				send(f.repo)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
	}
	if name, ok := strings.CutPrefix(path, repoPath+"/collaborators/"); ok {
		switch {
		case r.Method == "PUT":
			f.collab[name] = true
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(name, "/permission") && f.collab[strings.TrimSuffix(name, "/permission")]:
			send(object{"permission": "read", "user": f.users[strings.TrimSuffix(name, "/permission")]})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
		return
	}
	f.t.Errorf("unexpected %s %s", r.Method, path)
	w.WriteHeader(http.StatusNotFound)
}

func TestGitServerConformance(t *testing.T) {
	// Proves: GIT-67
	gitservertest.Run(t, func(t *testing.T) gitservertest.Target {
		f := &giteaFake{t: t, users: map[string]object{}, passwords: map[string]string{}, members: map[string]bool{}, teamRepos: map[string]bool{}, collab: map[string]bool{}, teams: []object{}, policy: []object{}}
		srv := httptest.NewTLSServer(http.HandlerFunc(f.handle))
		t.Cleanup(srv.Close)
		ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
		return gitservertest.Target{
			Factory: New,
			Config:  gitserver.Config{URL: srv.URL, CA: ca, Namespace: "platform", Token: "owner", Marker: "marker"},
			Project: gitserver.Project{Path: "platform/project", Branch: "main", Marker: "mark", ReaderName: "fixture", Operation: "temporary"},
			Control: f,
		}
	})
}
