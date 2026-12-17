package driver

import (
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons/gitlab/driver/gitlabtest"
	"github.com/crmarques/bootwright/addons/gitserver"
)

type memory struct {
	id     int64
	grants map[string]map[string][]byte
}

func (m *memory) SaveNamespace(id int64) error                { m.id = id; return nil }
func (m *memory) Load(role string) (map[string][]byte, error) { return m.grants[role], nil }
func (m *memory) Save(role string, p map[string][]byte) error { m.grants[role] = p; return nil }

func labProject() gitserver.Project {
	return gitserver.Project{Path: gitlabtest.Project, Branch: "main", Marker: "mark", ReaderName: "fixture", Operation: "temporary"}
}

func TestGrantRevocationOnRefusal(t *testing.T) {
	f := &gitlabtest.Lab{State: gitserver.State{Project: 15, Protected: true}, RefuseDeploy: true}
	repo := New(f.Start(t)).Repository(labProject())
	if err := repo.IssueReader(t.Context(), "15", func(map[string][]byte) error { t.Fatal("saved refused token"); return nil }); err == nil || f.State.Pending != 0 || f.Issued != 1 {
		t.Fatal("did not close temporary grant")
	}
}

// The GitLab adapter stores these exact keys and value formats. Reading
// them back and writing them again must not change a byte.
func TestStoredGitLabGrantBytes(t *testing.T) {
	// Proves: GIT-61, GIT-66
	f := &gitlabtest.Lab{}
	s := New(f.Start(t))
	store := &memory{grants: map[string]map[string][]byte{}}
	if status, err := s.Reconcile(t.Context(), store, strings.Repeat("a", 64), true); err != nil || !status.Ready {
		t.Fatal("reconcile", err)
	}
	for i, role := range []string{"reader", "writer"} {
		got := store.grants[role]
		want := map[string][]byte{"id": []byte(fmt.Sprint(101 + i)), "token": []byte(fmt.Sprint("private-", i+1)), "namespace": []byte("2"), "expires": got["expires"]}
		if !maps.EqualFunc(got, want, func(a, b []byte) bool { return string(a) == string(b) }) {
			t.Fatalf("%s stored %q, want %q", role, got, want)
		}
		if date, err := time.Parse(time.DateOnly, string(got["expires"])); err != nil || date.Format(time.DateOnly) != string(got["expires"]) || date.Before(time.Now().UTC().AddDate(0, 0, 89)) {
			t.Fatalf("%s expires %q", role, got["expires"])
		}
	}
	f.State = gitserver.State{Project: 15, Protected: true}
	var saved map[string][]byte
	if err := s.Repository(labProject()).IssueReader(t.Context(), "15", func(out map[string][]byte) error { saved = out; return nil }); err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{"username": []byte("reader"), "password": []byte("fixture-deploy"), "id": []byte("99"), "expires": []byte(f.State.ReaderExpires.UTC().Format(time.RFC3339))}
	if !maps.EqualFunc(saved, want, func(a, b []byte) bool { return string(a) == string(b) }) {
		t.Fatalf("reader stored %q, want %q", saved, want)
	}
}
