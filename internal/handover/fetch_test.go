package handover

import (
	"errors"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/store/git"
)

// Proves: COPIES-1, GIT-96
func TestFetchLoadsOnlyWhatIsNew(t *testing.T) {
	ctx := t.Context()
	s := startServer(t)
	r := s.repository()
	r.Write = Login{} // it has no need for it
	kept, err := git.InitKept(ctx, filepath.Join(t.TempDir(), "kept"), "sha1")
	if err != nil {
		t.Fatal(err)
	}
	loaded := ""
	keep := func(commit string, from *git.Repo) error {
		if commit != s.head() {
			t.Fatal(commit, s.head())
		}
		loaded = "nothing"
		if from == nil {
			return nil
		}
		out, err := exec.Command("git", "-C", from.Path(), "count-objects", "-v").Output()
		loaded = string(out)
		return errors.Join(err, git.Copy(ctx, from, kept, []string{commit}, nil), kept.SetTags(ctx, map[string]string{"base": commit}))
	}
	if err := r.Fetch(ctx, nil, "", keep); err != nil || loaded != "nothing" {
		t.Fatal("an empty repository:", err, loaded)
	}
	for i := range 5 {
		s.person("apps/base.yaml", strings.Repeat("a: 1\n", i+1))
	}
	if err := r.Fetch(ctx, kept, "", keep); err != nil || !strings.Contains(loaded, "count: 20\n") {
		t.Fatal(err, loaded)
	}
	old := s.head()
	if err := r.Fetch(ctx, kept, old, keep); err != nil || loaded != "nothing" {
		t.Fatal("the same commit:", err, loaded)
	}
	s.person("apps/base.yaml", "a: 2\n")
	s.watch = true
	if err := r.Fetch(ctx, kept, old, keep); err != nil || !strings.Contains(loaded, "count: 4\n") {
		t.Fatal(err, loaded)
	}
	for _, seen := range s.seen {
		if strings.Contains(seen, readPassword) {
			t.Fatal("others can see the password:", seen)
		}
	}
	if len(s.seen) == 0 || s.pushes != 0 {
		t.Fatal(len(s.seen), s.pushes)
	}

	// The server ends in the middle of the answer, and later knows the login no more.
	s.person("apps/base.yaml", "a: 3\n")
	loaded = ""
	asked := 0 // first for the list of branches
	s.cut = func(r *http.Request) bool {
		if r.Method == http.MethodPost {
			asked++
		}
		return asked >= 2 // curl asks once more
	}
	wantCode(t, r.Fetch(ctx, kept, old, keep), "git.refused", "git fetch")
	s.cut = nil
	r.Read.File = filepath.Join(filepath.Dir(r.Read.File), "writer") // another password
	wantCode(t, r.Fetch(ctx, kept, old, keep), "git.refused", "git ls-remote")
	if loaded != "" {
		t.Fatal("a failed fetch gives something:", loaded)
	}

	// The branch is gone, and only a longer name ends like it.
	r = s.repository()
	s.git(s.folder, "update-ref", "refs/other/refs/heads/main", s.head())
	s.git(s.folder, "update-ref", "-d", "refs/heads/main")
	if err := r.Fetch(ctx, kept, old, keep); err != nil || loaded != "nothing" {
		t.Fatal(err, loaded)
	}
}
