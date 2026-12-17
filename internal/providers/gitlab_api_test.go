package providers

import (
	"maps"
	"testing"

	"github.com/crmarques/bootwright/addons/gitlab/driver"
	"github.com/crmarques/bootwright/addons/gitlab/driver/gitlabtest"
	"github.com/crmarques/bootwright/addons/gitserver"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

type fixtureConnection struct {
	gitserver.Config
	access gitAccess
}

func (c fixtureConnection) server() managedServer {
	return managedServer{driver.New(c.Config), c.NamespaceID}
}
func (c fixtureConnection) project() managedProject {
	p := gitserver.Project{Path: gitlabtest.Project, Branch: "main", Marker: "mark", ReaderName: "fixture", Operation: "temporary"}
	return managedProject{c.server().Repository(p), c.access, p.ReaderName}
}

func startLab(t *testing.T, f *gitlabtest.Lab) fixtureConnection {
	t.Helper()
	cfg := f.Start(t)
	a := gitAccess{base: cfg.URL, namespace: "platform", pins: map[string]string{}}
	a.reader.CA = cfg.CA
	a.reader.Branch = "main"
	return fixtureConnection{cfg, a}
}

func TestGitLabProtection(t *testing.T) {
	f := &gitlabtest.Lab{State: gitserver.State{Project: 15, Protected: true}}
	g := startLab(t, f)
	if err := g.project().verifyProtected(t.Context(), "15"); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []*bool{&f.Foreign, &f.Force, &f.Admin, &f.Bot} {
		*flag = true
		if g.project().verifyProtected(t.Context(), "15") == nil {
			t.Error("accepted foreign or unsafe route")
		}
		*flag = false
	}
	if g.project().verifyProtected(t.Context(), "16") == nil || f.Issued != 0 {
		t.Fatal("read-only protection")
	}
}

func TestManagedGitLabBootstrap(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &gitlabtest.Lab{NoGroup: true}
	lab := startLab(t, f)
	lab.NamespaceID = 0
	p := managedGrants{c, "fixture", digest("generation")}
	if status, err := p.reconcile(ctx, lab.server(), false); err != nil || status.Ready || !f.NoGroup {
		t.Fatal("mutating observation", err)
	}
	if status, err := p.reconcile(ctx, lab.server(), true); err != nil || !status.Ready {
		t.Fatal("bootstrap", err)
	}
	lab.NamespaceID = 2
	if status, err := p.reconcile(ctx, lab.server(), false); err != nil || !status.Ready || f.Issued != 2 {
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
	if err := lab.project().verifyProtected(ctx, "15"); err != nil || f.State.Pending != 0 {
		t.Fatal("protection", err)
	}
	if status, err := p.reconcile(ctx, lab.server(), true); err != nil || !status.Ready || f.Issued != 3 {
		t.Fatal("repeated issuance", err)
	}
	// An existing native grant without a recorded value cannot be recovered by a second POST.
	lost := p
	lost.key = "lost"
	if _, err := lost.reconcile(ctx, lab.server(), true); err == nil || f.Issued != 3 {
		t.Fatal("issued duplicate grant")
	}
	f.Grants[0]["scopes"] = []string{"api"}
	if _, err := p.reconcile(ctx, lab.server(), true); err == nil || f.Issued != 3 {
		t.Fatal("accepted widened scope")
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
	fixture := &gitlabtest.Lab{NoGroup: true, FailWriter: true}
	lab := startLab(t, fixture)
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
	fixture.Marker = "GitOps automation " + g.grants().key
	o, err := g.Observe(ctx, s, engine.Record{})
	if err != nil || o.State != "absent" || o.Pin == "" || !fixture.NoGroup {
		t.Fatal(o, err)
	}
	if g.Act(ctx, s, engine.Record{}) == nil || !fixture.NoGroup {
		t.Fatal("unapproved group creation")
	}
	r := engine.Record{ApprovedPin: o.Pin}
	if g.Act(ctx, s, r) == nil || fixture.Issued != 1 {
		t.Fatal("lost partial issuance")
	}
	fixture.FailWriter = false
	if err = g.Act(ctx, s, r); err != nil || fixture.Issued != 2 {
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
	f := &gitlabtest.Lab{}
	lab := startLab(t, f)
	old := managedGrants{c, "fixture", digest("old")}
	next := managedGrants{c, "fixture", digest("new")}
	for _, p := range []managedGrants{old, next, next} {
		if status, err := p.reconcile(ctx, lab.server(), true); err != nil || !status.Ready {
			t.Fatal(err)
		}
	}
	if f.Issued != 4 {
		t.Fatal("issued twice")
	}
	a := lab.server()
	ids, err := old.grantIDs(lab.NamespaceID)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Retire(ctx, old.version, "reader", ids["writer"]); err == nil || len(f.Grants) != 4 {
		t.Fatal("wrong token retired")
	}
	duplicate := maps.Clone(f.Grants[0])
	duplicate["active"], duplicate["revoked"] = false, true
	f.Grants = append([]object{duplicate}, f.Grants...)
	if err = a.Retire(ctx, old.version, "reader", ids["reader"]); err == nil || len(f.Grants) != 5 {
		t.Fatal("ambiguous token history permitted retirement")
	}
	f.Grants = f.Grants[1:]
	for _, index := range []int{0, 0, 1} {
		grant := []string{"reader", "writer"}[index]
		if err = a.Retire(ctx, old.version, grant, ids[grant]); err != nil {
			t.Fatal(err)
		}
	}
	if status, err := next.reconcile(ctx, lab.server(), false); err != nil || !status.Ready || len(f.Grants) != 2 {
		t.Fatal("replacement lost", err)
	}
}
