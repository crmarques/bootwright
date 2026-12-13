package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

func testGitReconstruction(t *testing.T, c Context, r HTTPSRemote, dir string) {
	ctx := t.Context()
	c.repository = dir
	base := strings.TrimSuffix(r.URL, "/target.git")
	files := []desiredstate.SourceFile{desiredstate.NewSourceFile("env.yaml", []byte("apiVersion: bootwright.io/v1alpha1\nkind: Environment\nmetadata:\n  name: test\n\nspec:\n  domains:\n    base: example.test\n")),
		desiredstate.NewSourceFile("server.yaml", []byte("apiVersion: bootwright.io/v1alpha1\nkind: GitServer\nmetadata:\n  name: git\n\nspec:\n  external:\n    url: "+base+"\n    readCredentialsRef: read\n    writeCredentialsRef: write\n"))}
	for name, project := range map[string]string{"blueprint": "target", "ops": "ops", "missing": "missing"} {
		files = append(files, desiredstate.NewSourceFile(name+".yaml", []byte("apiVersion: bootwright.io/v1alpha1\nkind: GitRepository\nmetadata:\n  name: "+name+"\n\nspec:\n  serverRef: git\n  project: "+project+"\n  branch: main\n")))
	}
	head, err := c.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	next, err := c.Update(ctx, head, files, "reviewed")
	if err != nil {
		t.Fatal(err)
	}
	layer := c
	layer.repository = filepath.Join(filepath.Dir(dir), "ops.git")
	oid, err := layer.InitLayer(ctx, "main", []desiredstate.SourceFile{desiredstate.NewSourceFile("note", []byte("held"))}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	store := Store{Root: t.TempDir(), Account: "tester"}
	grant := recoveryGrant{URL: r.URL, Branch: "main", Username: string(r.User), Password: string(r.Password), CA: string(r.CA), Commit: next}
	ops := grant
	ops.URL, ops.Commit = base+"/ops.git", oid
	e := reconstruction{Context: c.ID, Name: "restored", Repositories: map[string]recoveryGrant{"blueprint": grant, "ops": ops}, Checked: time.Now().UTC(), Expires: time.Now().Add(time.Hour)}
	approve := func(review ReconstructionReview) error {
		if review.Heads["ops"] != oid || review.Heads["blueprint"] != next || len(review.Missing) != 1 || review.Missing[0] != "missing" {
			t.Fatal(review)
		}
		return nil
	}
	if _, err = store.reconstruct(ctx, e, false, approve); !errors.Is(err, isolationRequired) {
		t.Fatal("missing isolation", err)
	}
	e.IsolationProof = "fixture"
	if _, err = store.reconstruct(ctx, e, true, approve); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(store.Root, "contexts")); !os.IsNotExist(err) {
		t.Fatal("preview persisted a context")
	}
	if _, err = store.reconstruct(ctx, e, false, func(ReconstructionReview) error { return isolationRequired }); !errors.Is(err, isolationRequired) {
		t.Fatal("denied", err)
	}
	restored, err := store.reconstruct(ctx, e, false, approve)
	if err != nil || restored.ID != c.ID {
		t.Fatal("identity", err)
	}
	if got, err := restored.Head(ctx); err != nil || got != next {
		t.Fatal("lost commits", err)
	}
	copy, ok, err := restored.Layer(ctx, "ops", "main")
	if !ok || err != nil {
		t.Fatal("missing layer", err)
	}
	if got, err := copy.Head(ctx); err != nil || got != oid {
		t.Fatal("lost layer", err)
	}
	if keys, err := restored.Keyring(); err != nil || len(keys) > 0 {
		t.Fatal("imported credentials", err)
	}
	if state, err := restored.Records(); err != nil || state.Last != nil || len(state.Records) > 0 {
		t.Fatal("imported ownership", err)
	}
	if names, err := copy.git(ctx, nil, "remote"); err != nil || len(names) > 0 {
		t.Fatal("persisted remote", err)
	}
	e.Name = "duplicate"
	if _, err = store.reconstruct(ctx, e, false, approve); !errors.Is(err, isolationRequired) {
		t.Fatal("duplicate context ID", err)
	}
}
