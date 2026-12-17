package providers

import (
	"testing"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/addons/gitserver"
	"github.com/crmarques/bootwright/addons/gitserver/gitservertest"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// The managed Git step reaches its server only through the adapter lookup.
func TestManagedGitStepUsesInjectedAdapter(t *testing.T) {
	// Proves: GIT-60, GIT-61
	ctx := t.Context()
	rt := platformRuntime(t)
	c, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	rt.active = c
	fake := gitservertest.NewFake("platform")
	rt.adapters = func(addons.Package) gitserver.Factory { return fake.Factory }
	const id = "GitServer/platform-git"
	s := rt.steps[id]
	g := gitServer{rt, rt.index[id].Spec.(*api.GitServerSpec)}
	g.spec.Managed.URL = "https://127.0.0.1"
	for _, run := range rt.b.Runs {
		if run.Binding.Addon.Name == "gitlab" {
			run.Binding.Inputs.Values["host"] = "127.0.0.1"
		}
	}
	ca := []byte("fixture-ca")
	rt.op.SecretVersions = map[string]string{"gitlab-owner-token": "pin", "internal-ca-bundle": "ca"}
	rt.read = func(ref, login string) (map[string][]byte, map[string][]byte, error) {
		switch ref {
		case "internal-ca-bundle":
			return map[string][]byte{"ca.crt": ca}, nil, nil
		case "gitlab-owner-token":
			return map[string][]byte{"token": []byte("owner")}, nil, nil
		}
		t.Fatal("unexpected secret access", ref)
		return nil, nil, grantRefused
	}
	o, err := g.Observe(ctx, s, engine.Record{})
	if err != nil || o.State != "absent" || fake.Writes() != 0 {
		t.Fatal("observation", o, err)
	}
	if g.Act(ctx, s, engine.Record{}) == nil || fake.Writes() != 0 {
		t.Fatal("unapproved write")
	}
	r := engine.Record{ApprovedPin: o.Pin}
	if err = g.Act(ctx, s, r); err != nil || fake.Writes() == 0 {
		t.Fatal("approved write", err)
	}
	if o, err = g.Observe(ctx, s, r); err != nil || !o.Verified {
		t.Fatal("read back", o, err)
	}
	a, err := g.readerAccess()
	if err != nil || len(a.reader.Password) == 0 || len(a.writer.Password) != 0 {
		t.Fatal("fetch credential", err)
	}
}
