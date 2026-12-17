package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

// Proves: STATE-76, SAFETY-52.
func TestReconstructionFileHoldsNoCredential(t *testing.T) {
	for _, member := range []string{`"username":"reader"`, `"password":"secret"`} {
		doc := `{"context":"ctx-a","name":"restored","isolationProof":"receipt","checked":"2026-01-01T00:00:00Z","expires":"2026-01-01T00:10:00Z","repositories":{"blueprint":{"url":"https://git.example.test/p/blueprint.git","branch":"main","commit":"` + strings.Repeat("a", 40) + `",` + member + `}}}`
		var e reconstruction
		dec := json.NewDecoder(strings.NewReader(doc))
		dec.DisallowUnknownFields()
		if dec.Decode(&e) == nil {
			t.Fatal("the reconstruction file admitted", member)
		}
	}
}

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
	grant := recoveryGrant{URL: r.URL, Branch: "main", CA: string(r.CA), Commit: next}
	ops := grant
	ops.URL, ops.Commit = base+"/ops.git", oid
	e := reconstruction{Context: c.ID, Name: "restored", Repositories: map[string]recoveryGrant{"blueprint": grant, "ops": ops}, Checked: time.Now().UTC(), Expires: time.Now().Add(time.Hour)}
	approve := func(review ReconstructionReview) error {
		if review.Heads["ops"] != oid || review.Heads["blueprint"] != next || len(review.Missing) != 1 || review.Missing[0] != "missing" {
			t.Fatal(review)
		}
		return nil
	}
	login := ReadCredential{User: r.User, Password: r.Password}
	logins := map[string]ReadCredential{"blueprint": login, "ops": login}
	admitted := func() error { return nil }
	if _, err = store.reconstruct(ctx, e, logins, false, approve, admitted); !errors.Is(err, recoveryIncomplete) {
		t.Fatal("missing isolation", err)
	}
	e.IsolationProof = "fixture"
	for _, partial := range []map[string]ReadCredential{{"blueprint": login}, {"blueprint": login, "ops": {User: r.User}}, {"blueprint": login, "ops": login, "missing": login}} {
		if _, err = store.reconstruct(ctx, e, partial, true, approve, admitted); !errors.Is(err, recoveryIncomplete) {
			t.Fatal("incomplete credentials", partial, err)
		}
	}
	if _, err = store.reconstruct(ctx, e, logins, true, approve, admitted); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(store.Root, "contexts")); !os.IsNotExist(err) {
		t.Fatal("preview persisted a context")
	}
	if _, err = store.reconstruct(ctx, e, logins, false, func(ReconstructionReview) error { return isolationRequired }, admitted); !errors.Is(err, isolationRequired) {
		t.Fatal("denied", err)
	}
	if _, err = store.reconstruct(ctx, e, logins, false, approve, func() error { return errors.New("changed") }); !errors.Is(err, recoveryIncomplete) {
		t.Fatal("changed after admission", err)
	}
	if _, err = os.Stat(filepath.Join(store.Root, "contexts")); !os.IsNotExist(err) {
		t.Fatal("a changed file persisted a context")
	}
	restored, err := store.reconstruct(ctx, e, logins, false, approve, admitted)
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
	if err = filepath.WalkDir(store.Root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err == nil && bytes.Contains(data, r.Password) {
			t.Error("stored the read credential in", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	e.Name = "duplicate"
	if _, err = store.reconstruct(ctx, e, logins, false, approve, admitted); !errors.Is(err, isolationRequired) {
		t.Fatal("duplicate context ID", err)
	}
}
