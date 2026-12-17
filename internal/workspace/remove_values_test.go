package workspace

import (
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func TestDeleteSecret(t *testing.T) {
	ctx := t.Context()
	c, err := (Store{Root: t.TempDir(), Account: "test"}).Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	id, err := c.Set("test", &api.SecretSpec{Type: "token"}, "", "", []byte("fixture"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	confirm := func(version string, n int) error {
		if version != id || n != 1 {
			t.Fatal("unexpected review")
		}
		return nil
	}
	if err = c.DeleteSecret(ctx, "test", confirm, true); err != nil {
		t.Fatal(err)
	}
	op := &engine.Operation{ID: "op-" + strings.Repeat("1", 32), SecretVersions: map[string]string{"test": id}, Plan: &plan.Plan{}}
	state := &engine.State{Last: op, Records: map[string]engine.Record{}}
	check := func() {
		if err = c.Save(state); err != nil {
			t.Fatal(err)
		}
		if err = c.DeleteSecret(ctx, "test", confirm, false); !errors.Is(err, inUse) || !strings.Contains(err.Error(), "in context test") {
			t.Fatal("removed pinned value", err)
		}
	}
	check()
	if !strings.Contains(err.Error(), "Secret test is pinned by an open rotation, an unfinished operation") {
		t.Fatal(err)
	}
	op.Complete = true
	state.Records["Machine/a"] = engine.Record{Pins: op.SecretVersions}
	check()
	if !strings.Contains(err.Error(), "Secret test is used by the installed record Machine/a in context test; destroy or forget that object") {
		t.Fatal(err)
	}
	delete(state.Records, "Machine/a")
	if err = c.Save(state); err != nil {
		t.Fatal(err)
	}
	if err = c.DeleteSecret(ctx, "test", confirm, false); err != nil {
		t.Fatal(err)
	}
	ring, err := c.Keyring()
	if err != nil || ring.Current("test").ID != "" {
		t.Fatal("credential retained", err)
	}
}

func TestCatalogConsumers(t *testing.T) {
	ctx := t.Context()
	store := Store{Root: t.TempDir(), Account: "test"}
	if _, err := store.DefaultPackages(true); err != nil {
		t.Fatal(err)
	}
	active, err := store.Init(ctx, "another", nil)
	if err != nil {
		t.Fatal(err)
	}
	review := func(r CatalogRemoval) error {
		if len(r.Digest) != 64 {
			t.Fatal("missing digest")
		}
		return nil
	}
	layer, _, err := active.Layer(ctx, "ops", "main")
	if err != nil {
		t.Fatal(err)
	}
	file := desiredstate.NewSourceFile("release/metadata.yaml", []byte("apiVersion: bootwright.io/v1alpha1\nkind: AddonContent\nmetadata:\n  name: release\n\nspec:\n  addon:\n    name: openshift-release\n    version: 0.1.0\n\n  steps:\n    - name: release\n      renderer: kustomize\n"))
	if _, err = layer.InitLayer(ctx, "main", []desiredstate.SourceFile{file}, "fixture"); err != nil {
		t.Fatal(err)
	}
	err = store.DeleteCatalog(ctx, "openshift-release", "0.1.0", review, false)
	if want := "destroy.in-use: catalog add-on openshift-release version 0.1.0 is used by context another (AddonContent/release in the ops repository); remove that use, or delete the context with bootwright context delete --name another (--abandon gives it up with what it owns; preview with --dry-run), then run the same command again"; !errors.Is(err, inUse) || err.Error() != want {
		t.Fatal("deleted package with a Git consumer", err)
	}
	if err = store.DeleteCatalog(ctx, "tuned-profile", "0.1.0", review, false); err != nil {
		t.Fatal(err)
	}
	pkgs, err := store.Packages()
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range pkgs {
		if pkg.Ref.Name == "tuned-profile" {
			t.Fatal("resurrected deleted package")
		}
	}
}
