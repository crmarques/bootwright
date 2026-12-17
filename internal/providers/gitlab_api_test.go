package providers

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons/gitlab/driver"
	"github.com/crmarques/bootwright/addons/gitserver"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

type labFixture struct {
	marker                                                                 string
	failWriter                                                             bool
	mu                                                                     sync.Mutex
	issued, readerChecks                                                   int
	failClose, refuseDeploy, badScope, noGroup, foreign, force, admin, bot bool
	revokedReader, dropReader                                              bool
	state                                                                  grantState
	grants                                                                 []object
}

func branchDefaults() object {
	levels := []object{{"access_level": 40}}
	return object{"allowed_to_push": levels, "allowed_to_merge": levels, "allow_force_push": false, "developer_can_initial_push": false}
}

type fixtureConnection struct {
	gitserver.Config
	access gitAccess
}

func (c fixtureConnection) server() managedServer {
	return managedServer{driver.New(c.Config), c.NamespaceID}
}
func (c fixtureConnection) project() managedProject {
	p := gitserver.Project{Path: "platform/project", Branch: "main", Marker: "mark", ReaderName: "fixture", Operation: "temporary"}
	return managedProject{c.server().Repository(p), c.access, p.ReaderName}
}

func (f *labFixture) start(t *testing.T) fixtureConnection {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		if r.Method == "GET" && path == "/platform/project.git/info/refs" {
			f.readerChecks++
			if f.dropReader {
				panic(http.ErrAbortHandler)
			}
			user, password, ok := r.BasicAuth()
			if token != "" || r.URL.Query().Get("service") != "git-upload-pack" || !ok || user != "reader" || password != "fixture-deploy" || f.revokedReader {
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
			f.state.Project = 15
			send(object{"id": 15, "path_with_namespace": "platform/project", "visibility": "private"})
			return
		}
		if r.Method == "POST" && path == "/projects/15/protected_branches" {
			b := decode()
			if token != "test-grant" || b["name"] != "main" || b["allow_force_push"] != false || b["push_access_level"] != float64(40) || b["merge_access_level"] != float64(40) {
				t.Error("invalid policy")
			}
			f.state.Protected = true
			levels := []object{{"access_level": 40}}
			send(object{"name": "main", "push_access_levels": levels, "merge_access_levels": levels, "allow_force_push": false})
			return
		}
		if r.Method == "POST" && path == "/projects/15/deploy_tokens" {
			if token != "test-grant" || f.state.Pending != 1 || f.state.ReaderID != 0 {
				t.Error("unscoped or repeated issuance")
			}
			if f.refuseDeploy {
				w.WriteHeader(403)
				return
			}
			body := decode()
			if body["name"] != "fixture" || fmt.Sprint(body["scopes"]) != "[read_repository]" {
				t.Error("deploy token scope")
			}
			f.state.ReaderID = 99
			f.state.ReaderExpires = time.Now().UTC().Add(time.Hour).Truncate(time.Second)
			send(object{"id": 99, "name": "fixture", "username": "reader", "token": "fixture-deploy", "expires_at": f.state.ReaderExpires, "scopes": []string{"read_repository"}})
			return
		}
		if token != "owner-secret" {
			t.Error("invalid owner authentication")
			w.WriteHeader(403)
			return
		}
		group := object{"id": 2, "full_path": "platform", "description": "marker", "visibility": "private", "project_creation_level": "maintainer", "default_branch_protection_defaults": branchDefaults()}
		if f.marker != "" {
			group["description"] = f.marker
		}
		if f.foreign {
			group["description"] = "unrelated"
		}
		switch r.Method + " " + path {
		case "GET /user":
			send(object{"id": 42, "username": "owner", "state": "active", "is_admin": f.admin, "bot": f.bot})
		case "GET /personal_access_tokens/self":
			send(object{"id": 45, "active": true, "user_id": 42, "scopes": []string{"api"}, "expires_at": time.Now().UTC().Add(48 * time.Hour).Format(time.DateOnly)})
		case "GET /groups/platform":
			if f.noGroup {
				w.WriteHeader(404)
				return
			}
			send(group)
		case "POST /groups":
			b := decode()
			if !f.noGroup || b["visibility"] != "private" || b["path"] != "platform" || b["description"] != group["description"] || digest(b["default_branch_protection_defaults"]) != digest(branchDefaults()) {
				t.Error("unverified group creation")
			}
			f.noGroup = false
			send(group)
		case "GET /groups/2/members/42":
			send(object{"id": 42, "access_level": 50, "state": "active"})
		case "GET /groups/2/access_tokens":
			out := append([]object{}, f.grants...)
			if f.state.Pending > 0 {
				out = append(out, object{"id": 55, "active": true, "name": "temporary", "scopes": []string{"api"}, "access_level": 40, "expires_at": time.Now().UTC().Add(24 * time.Hour).Format(time.DateOnly)})
			}
			send(out)
		case "POST /groups/2/access_tokens":
			b := decode()
			if f.failWriter && fmt.Sprint(b["scopes"]) == "[write_repository]" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			f.issued++
			b["active"] = true
			if b["name"] == "temporary" {
				if f.state.Pending != 0 || fmt.Sprint(b["scopes"]) != "[api]" || b["access_level"] != float64(40) {
					t.Error("invalid temporary grant")
				}
				f.state.Pending = 1
				b["token"] = "test-grant"
				b["id"] = 55
			} else {
				b["id"] = 100 + f.issued
				if f.badScope {
					b["scopes"] = []string{"api"}
				}
				f.grants = append(f.grants, b)
				b["token"] = fmt.Sprint("private-", f.issued)
			}
			send(b)
			delete(b, "token")
		case "DELETE /groups/2/access_tokens/101", "DELETE /groups/2/access_tokens/102":
			for i, grant := range f.grants {
				if path == "/groups/2/access_tokens/"+fmt.Sprint(grant["id"]) {
					f.grants = append(f.grants[:i], f.grants[i+1:]...)
					w.WriteHeader(204)
					return
				}
			}
			t.Error("duplicate grant retirement")
			w.WriteHeader(404)
		case "DELETE /groups/2/access_tokens/55":
			if f.failClose {
				w.WriteHeader(403)
				return
			}
			f.state.Pending = 0
			w.WriteHeader(204)
		case "GET /projects/platform/project":
			if f.state.Project == 0 {
				w.WriteHeader(404)
				return
			}
			send(object{"id": f.state.Project, "path_with_namespace": "platform/project", "namespace": object{"id": 2}, "visibility": "private", "description": "mark", "archived": false})
		case "GET /projects/15/protected_branches":
			if !f.state.Protected {
				send([]object{})
				return
			}
			levels := []object{{"access_level": 40}}
			send([]object{{"name": "main", "push_access_levels": levels, "merge_access_levels": levels, "allow_force_push": f.force}})
		case "GET /projects/15/deploy_tokens":
			if f.state.ReaderID == 0 {
				send([]object{})
				return
			}
			send([]object{{"id": f.state.ReaderID, "name": "fixture", "expires_at": f.state.ReaderExpires, "scopes": []string{"read_repository"}}})
		default:
			t.Errorf("unexpected API call %s %s", r.Method, path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	a := gitAccess{base: srv.URL, namespace: "platform", pins: map[string]string{}}
	a.reader.CA = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	a.reader.Branch = "main"
	return fixtureConnection{gitserver.Config{URL: a.base, Namespace: "platform", Token: "owner-secret", CA: a.reader.CA, NamespaceID: 2, Marker: "marker"}, a}
}

func TestGrantRevocationOnRefusal(t *testing.T) {
	f := &labFixture{state: grantState{Project: 15, Protected: true}, refuseDeploy: true}
	g := f.start(t)
	if err := g.project().IssueReader(t.Context(), "15", func(map[string][]byte) error { t.Fatal("saved refused token"); return nil }); err == nil || f.state.Pending != 0 || f.issued != 1 {
		t.Fatal("did not close temporary grant")
	}
}

func TestGitLabProtection(t *testing.T) {
	f := &labFixture{state: grantState{Project: 15, Protected: true}}
	g := f.start(t)
	if err := g.project().verifyProtected(t.Context(), "15"); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []*bool{&f.foreign, &f.force, &f.admin, &f.bot} {
		*flag = true
		if g.project().verifyProtected(t.Context(), "15") == nil {
			t.Error("accepted foreign or unsafe route")
		}
		*flag = false
	}
	if g.project().verifyProtected(t.Context(), "16") == nil || f.issued != 0 {
		t.Fatal("read-only protection")
	}
}

func TestManagedGitLabBootstrap(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &labFixture{noGroup: true}
	lab := f.start(t)
	lab.NamespaceID = 0
	p := managedGrants{c, "fixture", digest("generation")}
	if status, err := p.reconcile(ctx, lab.server(), false); err != nil || status.Ready || !f.noGroup {
		t.Fatal("mutating observation", err)
	}
	if status, err := p.reconcile(ctx, lab.server(), true); err != nil || !status.Ready {
		t.Fatal("bootstrap", err)
	}
	lab.NamespaceID = 2
	if status, err := p.reconcile(ctx, lab.server(), false); err != nil || !status.Ready || f.issued != 2 {
		t.Fatal("read-back", err)
	}
	reader, err := p.login("reader", lab.access.reader.CA)
	if err != nil || string(reader.Password) != "private-1" {
		t.Fatal("reader", err)
	}
	writer, err := p.login("writer", lab.access.reader.CA)
	if err != nil || string(writer.Password) != "private-2" {
		t.Fatal("writer", err)
	}
	if err := lab.project().Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := lab.project().verifyProtected(ctx, "15"); err != nil || f.state.Pending != 0 {
		t.Fatal("protection", err)
	}
	if status, err := p.reconcile(ctx, lab.server(), true); err != nil || !status.Ready || f.issued != 3 {
		t.Fatal("repeated issuance", err)
	}
	// An existing native grant without a recorded value cannot be recovered by a second POST.
	lost := p
	lost.key = "lost"
	if _, err := lost.reconcile(ctx, lab.server(), true); err == nil || f.issued != 3 {
		t.Fatal("issued duplicate grant")
	}
	f.grants[0]["scopes"] = []string{"api"}
	if _, err := p.reconcile(ctx, lab.server(), true); err == nil || f.issued != 3 {
		t.Fatal("accepted widened scope")
	}
}

// The GitLab adapter stores these exact keys and value formats. Reading
// them back and writing them again must not change a byte.
func TestStoredGitLabGrantBytes(t *testing.T) {
	// Proves: GIT-61, GIT-66
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &labFixture{}
	lab := f.start(t)
	p := managedGrants{c, "fixture", digest("generation")}
	if status, err := p.reconcile(ctx, lab.server(), true); err != nil || !status.Ready {
		t.Fatal("reconcile", err)
	}
	for i, role := range []string{"reader", "writer"} {
		got, err := p.Load(role)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string][]byte{"id": []byte(fmt.Sprint(101 + i)), "token": []byte(fmt.Sprint("private-", i+1)), "namespace": []byte("2"), "expires": got["expires"]}
		if !maps.EqualFunc(got, want, func(a, b []byte) bool { return string(a) == string(b) }) {
			t.Fatalf("%s stored %q, want %q", role, got, want)
		}
		if date, err := time.Parse(time.DateOnly, string(got["expires"])); err != nil || date.Format(time.DateOnly) != string(got["expires"]) || date.Before(time.Now().UTC().AddDate(0, 0, 89)) {
			t.Fatalf("%s expires %q", role, got["expires"])
		}
	}
	f.state = grantState{Project: 15, Protected: true}
	var saved map[string][]byte
	if err := lab.project().IssueReader(ctx, "15", func(out map[string][]byte) error { saved = out; return nil }); err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{"username": []byte("reader"), "password": []byte("fixture-deploy"), "id": []byte("99"), "expires": []byte(f.state.ReaderExpires.UTC().Format(time.RFC3339))}
	if !maps.EqualFunc(saved, want, func(a, b []byte) bool { return string(a) == string(b) }) {
		t.Fatalf("reader stored %q, want %q", saved, want)
	}
}

func TestControllerGrantExpiry(t *testing.T) {
	for _, days := range []int{-1, 0, 20, 90} {
		date := time.Now().UTC().AddDate(0, 0, days).Format(time.DateOnly)
		soon, err := gitserver.Expiry(date)
		if days <= 0 {
			if err == nil || err.Error() != "secrets.expired" {
				t.Fatal("accepted expired grant", err)
			}
		} else if err != nil || soon != (days <= 30) {
			t.Fatal("incorrect expiry warning", days, soon, err)
		}
	}
}

func TestGitServerEnrollment(t *testing.T) {
	ctx := t.Context()
	rt := platformRuntime(t)
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	rt.active = c
	fixture := &labFixture{noGroup: true, failWriter: true}
	lab := fixture.start(t)
	const id = "GitServer/platform-git"
	s := rt.steps[id]
	g := gitServer{rt, rt.index[id].Spec.(*api.GitServerSpec)}
	g.spec.Managed.URL = lab.access.base
	for _, run := range rt.b.Runs {
		if run.Binding.Addon.Name == "gitlab" {
			run.Binding.Inputs.Values["host"] = "127.0.0.1"
		}
	}
	rt.op.SecretVersions = map[string]string{"gitlab-owner-token": "pin", "internal-ca-bundle": "ca"}
	rt.read = func(ref, login string) (map[string][]byte, map[string][]byte, error) {
		switch ref {
		case "internal-ca-bundle":
			return map[string][]byte{"ca.crt": lab.access.reader.CA}, nil, nil
		case "gitlab-owner-token":
			return map[string][]byte{"token": []byte(lab.Token)}, nil, nil
		default:
			t.Fatal("unexpected secret access", ref)
			return nil, nil, grantRefused
		}
	}
	fixture.marker = "GitOps automation " + g.grants().key
	o, err := g.Observe(ctx, s, engine.Record{})
	if err != nil || o.State != "absent" || o.Pin == "" || !fixture.noGroup {
		t.Fatal(o, err)
	}
	if g.Act(ctx, s, engine.Record{}) == nil || !fixture.noGroup {
		t.Fatal("unapproved group creation")
	}
	r := engine.Record{ApprovedPin: o.Pin}
	if g.Act(ctx, s, r) == nil || fixture.issued != 1 {
		t.Fatal("lost partial issuance")
	}
	fixture.failWriter = false
	if err = g.Act(ctx, s, r); err != nil || fixture.issued != 2 {
		t.Fatal("repeated reader issuance", err)
	}
	if o, err = g.Observe(ctx, s, r); err != nil || !o.Verified || o.Identity != lab.access.base {
		t.Fatal(o, err)
	}
	rt.read = func(ref, login string) (map[string][]byte, map[string][]byte, error) {
		if ref != "internal-ca-bundle" {
			t.Fatal("Git client opened Owner token")
		}
		return map[string][]byte{"ca.crt": lab.access.reader.CA}, nil, nil
	}
	a, err := g.readerAccess()
	if err != nil || len(a.writer.Password) != 0 || string(a.reader.Password) != "private-1" {
		t.Fatal("fetch credential", err)
	}
	a, err = g.accessGit()
	if err != nil || string(a.writer.Password) != "private-2" {
		t.Fatal("writer credential", err)
	}
	rt.op.SecretVersions["gitlab-owner-token"] = "replacement"
	if _, err = g.accessGit(); err == nil {
		t.Fatal("reused prior credentials under a new pin")
	}
}

func TestGrantRetirementRequiresExactIDAndResumes(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &labFixture{}
	lab := f.start(t)
	old := managedGrants{c, "fixture", digest("old")}
	next := managedGrants{c, "fixture", digest("new")}
	for _, p := range []managedGrants{old, next, next} {
		if status, err := p.reconcile(ctx, lab.server(), true); err != nil || !status.Ready {
			t.Fatal(err)
		}
	}
	if f.issued != 4 {
		t.Fatal("issued twice")
	}
	a := lab.server()
	ids, err := old.grantIDs(lab.NamespaceID)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Retire(ctx, old.version, "reader", ids["writer"]); err == nil || len(f.grants) != 4 {
		t.Fatal("wrong token retired")
	}
	duplicate := maps.Clone(f.grants[0])
	duplicate["active"], duplicate["revoked"] = false, true
	f.grants = append([]object{duplicate}, f.grants...)
	if err = a.Retire(ctx, old.version, "reader", ids["reader"]); err == nil || len(f.grants) != 5 {
		t.Fatal("ambiguous token history permitted retirement")
	}
	f.grants = f.grants[1:]
	for _, index := range []int{0, 0, 1} {
		grant := []string{"reader", "writer"}[index]
		if err = a.Retire(ctx, old.version, grant, ids[grant]); err != nil {
			t.Fatal(err)
		}
	}
	if status, err := next.reconcile(ctx, lab.server(), false); err != nil || !status.Ready || len(f.grants) != 2 {
		t.Fatal("replacement lost", err)
	}
}
