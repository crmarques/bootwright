package driver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

type grantFake struct {
	created   time.Time
	users     map[string]object
	passwords map[string]string
	members   map[string]bool
	teams     []object
	nextUser  int
	t         *testing.T
}

func (f *grantFake) handle(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	send := func(v any) {
		if err := json.NewEncoder(w).Encode(v); err != nil {
			f.t.Error(err)
		}
	}
	info := object{"id": 30, "full_name": "platform/layer", "owner": object{"id": 7}, "private": true, "archived": false, "description": "mark"}
	switch r.Method + " " + path {
	case "GET /user":
		send(object{"id": 4, "login": "operator", "is_admin": true, "active": true})
	case "GET /orgs/platform":
		send(object{"id": 7, "username": "platform", "visibility": "private", "description": "fixture"})
	case "GET /users/operator/orgs/platform/permissions":
		send(object{"is_owner": true})
	case "GET /orgs/platform/teams":
		if r.URL.Query().Get("page") == "1" {
			send(f.teams)
		} else {
			send([]object{})
		}
	case "POST /orgs/platform/teams":
		var body object
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			f.t.Error("bad body")
		}
		team := object{"id": 20 + len(f.teams), "name": body["name"], "description": body["description"], "includes_all_repositories": false, "can_create_org_repo": false, "units_map": body["units_map"]}
		f.teams = append(f.teams, team)
		send(team)
	case "POST /admin/users":
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			f.t.Error("bad body")
		}
		name := body["username"].(string)
		f.nextUser++
		f.users[name] = object{"id": 100 + f.nextUser, "login": name, "is_admin": false, "active": true, "restricted": true, "prohibit_login": false, "created": f.created}
		f.passwords[name] = body["password"].(string)
		send(f.users[name])
	case "GET /repos/platform/layer", "GET /teams/20/repos/platform/layer", "GET /teams/21/repos/platform/layer":
		send(info)
	case "GET /repos/platform/layer/branch_protections":
		send([]object{{"rule_name": "main", "enable_push": true, "enable_force_push": false, "enable_push_whitelist": true, "push_whitelist_teams": []string{"bw-writer"}, "push_whitelist_deploy_keys": false}})
	case "PUT /repos/platform/layer/collaborators/reader":
		w.WriteHeader(http.StatusNoContent)
	case "GET /repos/platform/layer/collaborators/reader/permission":
		send(object{"permission": "read", "user": f.users["reader"]})
	default:
		if name, ok := strings.CutPrefix(path, "/users/"); ok {
			if u, found := f.users[name]; found {
				send(u)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		if rest, ok := strings.CutPrefix(path, "/teams/"); ok && strings.Contains(rest, "/members/") {
			name := rest[strings.Index(rest, "/members/")+len("/members/"):]
			if r.Method == "PUT" {
				f.members[rest] = true
				w.WriteHeader(http.StatusNoContent)
			} else if f.members[rest] {
				send(f.users[name])
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		f.t.Errorf("unexpected %s %s", r.Method, path)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *grantFake) server(t *testing.T) server {
	t.Helper()
	s := fixture(t, f.handle)
	s.NamespaceID = 7
	return s
}

func newGrantFake(t *testing.T) *grantFake {
	return &grantFake{created: time.Now().UTC().Add(-time.Hour).Truncate(time.Second), users: map[string]object{}, passwords: map[string]string{}, members: map[string]bool{}, teams: []object{}, t: t}
}

// The drivers store these exact keys and value formats. Reading them back
// and writing them again must not change a byte.
func TestStoredControllerGrantBytes(t *testing.T) {
	// Proves: GIT-61, GIT-62
	f := newGrantFake(t)
	s := f.server(t)
	version := strings.Repeat("a", 64)
	store := &memory{grants: map[string]map[string][]byte{}}
	if status, err := s.Reconcile(t.Context(), store, version, true); err != nil || !status.Ready {
		t.Fatal("reconcile", err)
	}
	for i, role := range []string{"reader", "writer"} {
		name := "bw-" + role + "-" + version[:24]
		want := map[string][]byte{
			"username":  []byte(name),
			"password":  []byte(f.passwords[name]),
			"id":        []byte(fmt.Sprint(f.users[name]["id"])),
			"namespace": []byte("7"),
			"team":      []byte(fmt.Sprint(20 + i)),
			"expires":   []byte(f.created.AddDate(0, 0, 90).Format("2006-01-02")),
		}
		if got := store.grants[role]; !equalParts(got, want) || !strings.HasSuffix(string(got["password"]), "aA1!") {
			t.Fatalf("%s stored %q, want %q", role, got, want)
		}
	}
	before := map[string]map[string][]byte{}
	for role, parts := range store.grants {
		before[role] = maps.Clone(parts)
	}
	if status, err := s.Reconcile(t.Context(), store, version, false); err != nil || !status.Ready {
		t.Fatal("replay", err)
	}
	for role := range before {
		if !equalParts(store.grants[role], before[role]) {
			t.Fatalf("%s changed on replay", role)
		}
	}
}

func TestStoredReaderGrantBytes(t *testing.T) {
	// Proves: GIT-61, GIT-62
	f := newGrantFake(t)
	s := f.server(t)
	version := strings.Repeat("b", 64)
	if status, err := s.Reconcile(t.Context(), &memory{grants: map[string]map[string][]byte{}}, version, true); err != nil || !status.Ready {
		t.Fatal("reconcile", err)
	}
	repo := s.Repository(gitserver.Project{Path: "platform/layer", Branch: "main", Marker: "mark", ReaderName: "reader"})
	var saved map[string][]byte
	if err := repo.IssueReader(t.Context(), "30", func(out map[string][]byte) error { saved = out; return nil }); err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{
		"username": []byte("reader"),
		"password": []byte(f.passwords["reader"]),
		"id":       []byte(fmt.Sprint(f.users["reader"]["id"])),
		"expires":  []byte(f.created.AddDate(0, 0, 90).Format(time.RFC3339)),
	}
	if !equalParts(saved, want) {
		t.Fatalf("stored %q, want %q", saved, want)
	}
}

func equalParts(a, b map[string][]byte) bool {
	return maps.EqualFunc(a, b, func(x, y []byte) bool { return string(x) == string(y) })
}
