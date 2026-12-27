package handover

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/git"
)

func mustPush(t *testing.T, r *Repository, p Push) string {
	t.Helper()
	commit, err := r.Push(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	return commit
}

// Proves: GIT-90, GIT-91, GIT-93, GIT-94, GIT-96, HANDOVER-4, HANDOVER-6
func TestFirstPush(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	s.watch = true
	r := s.repository()
	if commit, files, err := r.Look(t.Context(), nil, nil); err != nil || commit != "" {
		t.Errorf("an empty project: %q, %v", commit, err)
	} else if changes, err := Changes(nil, files); err != nil || len(changes) > 0 {
		t.Errorf("an empty project: %v, %v", changes, err)
	}
	var known []string
	commit := mustPush(t, r, first(&known))
	if commit != s.head() || !slices.Equal(known, []string{commit}) {
		t.Errorf("pushed %s, announced %v, the server has %s", commit, known, s.head())
	}
	want := map[string]string{"README.md": "mine", "tool.sh": "#!/bin/sh", "a/common/one/x.yaml": "own: true", "a/clusters/west/one/kustomization.yaml": "kind: Kustomization"}
	if got := s.files(); !maps.Equal(got, want) {
		t.Errorf("got %v", got)
	}
	if mode := s.git(s.folder, "ls-tree", "main", "tool.sh"); !strings.HasPrefix(mode, "100755") {
		t.Errorf("a program lost its mode: %s", mode)
	}
	about := s.git(s.folder, "log", "-1", "--format=%an <%ae> %at %cn <%ce> %ct%n%B", "main")
	if about != "Bootwright <bootwright@127.0.0.1> 1700000000 Bootwright <bootwright@127.0.0.1> 1700000000\n"+
		"Hand over the content of demo\n\nInput: 1111111111111111111111111111111111111111\nRun: a on west\nRun: b on west" {
		t.Errorf("the commit is\n%s", about)
	}

	// Again: nothing new, with the record and without it.
	pushes := s.pushes
	none := []string{}
	if again := mustPush(t, r, first(&known)); again != commit {
		t.Errorf("got %s", again)
	}
	if again := mustPush(t, r, first(&none)); again != commit || s.pushes != pushes {
		t.Errorf("got %s after %d pushes", again, s.pushes-pushes)
	}

	// The same push to another empty project gives the same commit.
	other := startServer(t)
	if same := mustPush(t, other.repository(), first(&none)); same != commit {
		t.Errorf("got %s and %s", commit, same)
	}

	if !slices.ContainsFunc(s.seen, func(text string) bool { return strings.Contains(text, "LOGIN_FILE=/") }) {
		t.Error("the test did not see the processes")
	}
	for _, text := range s.seen {
		if strings.Contains(text, "a-password") {
			t.Fatalf("everybody can see the password: %q", text)
		}
	}
}

// Proves: GIT-90
func TestEmptyPush(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	var known []string
	p := first(&known)
	p.Base, p.Parts = nil, nil
	if commit := mustPush(t, s.repository(), p); commit != s.head() || len(s.files()) != 0 {
		t.Errorf("got %s with %v", commit, s.files())
	}
}

// Proves: GIT-91, GIT-32, HANDOVER-5
func TestLaterPush(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	r := s.repository()
	var known []string
	before := mustPush(t, r, first(&known))
	s.person("a/common/one/x.yaml", "own: changed")
	s.person("c/common/one/there.yaml", "a: 1")
	after := s.head()

	p := first(&known)
	p.Base = fstest.MapFS{"README.md": {Data: []byte("changed here")}}
	if commit := mustPush(t, r, p); commit != after {
		t.Errorf("nothing is missing, and the push gives %s", commit)
	}
	p.Parts["b/common/one"] = map[string][]byte{"b/common/one/y.yaml": []byte("b: 1")}
	p.Parts["c/common/one"] = map[string][]byte{"c/common/one/z.yaml": []byte("c: 1")}
	commit := mustPush(t, r, p)
	want := map[string]string{"README.md": "mine", "tool.sh": "#!/bin/sh", "a/common/one/x.yaml": "own: changed", "a/clusters/west/one/kustomization.yaml": "kind: Kustomization",
		"c/common/one/there.yaml": "a: 1", "b/common/one/y.yaml": "b: 1"}
	if got := s.files(); !maps.Equal(got, want) {
		t.Errorf("got %v", got)
	}
	if parent := s.git(s.folder, "rev-parse", "main^"); parent != after || commit != s.head() || !slices.Contains(known, before) {
		t.Errorf("the parent is %s", parent)
	}
}

// Proves: GIT-91, HANDOVER-4
func TestForeignBranch(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	s.person("README.md", "of somebody else")
	head := s.head()
	known := []string{"2222222222222222222222222222222222222222"} // announced once, and never pushed
	_, err := s.repository().Push(t.Context(), first(&known))
	wantCode(t, err, "handover.not-empty", "`main`")
	if s.head() != head || s.pushes > 0 || len(known) > 1 {
		t.Errorf("there was an effect: %v", known)
	}
}

// Proves: GIT-92
func TestBranchMoves(t *testing.T) {
	t.Parallel()
	moving := func(s *server, times int) {
		s.between = func(r *http.Request) {
			if r.Method == http.MethodGet && strings.Contains(r.URL.RawQuery, "git-receive-pack") && times > 0 {
				times--
				s.person("moved.txt", strings.Repeat("x", times+1))
			}
		}
	}
	for _, one := range []struct {
		times int
		code  string
	}{{1, ""}, {2, ""}, {100, "git.refused"}} {
		s := startServer(t)
		r := s.repository()
		var known []string
		mustPush(t, r, first(&known))
		p := first(&known)
		p.Parts["b"] = map[string][]byte{"b/y.yaml": []byte("b: 1")}
		moving(s, one.times)
		commit, err := r.Push(t.Context(), p)
		s.between = nil
		if one.code != "" {
			wantCode(t, err, one.code, "three pushes")
			if len(known) != 4 {
				t.Errorf("%d commits were announced", len(known))
			}
			continue
		}
		if err != nil || commit != s.head() {
			t.Errorf("%d: %s, %v", one.times, commit, err)
		}
		if files := s.files(); files["moved.txt"] == "" || files["b/y.yaml"] == "" || files["README.md"] != "mine" {
			t.Errorf("%d: %v", one.times, files)
		}
	}
	// Somebody makes the branch while the first push is on its way.
	s := startServer(t)
	moving(s, 1)
	var known []string
	_, err := s.repository().Push(t.Context(), first(&known))
	s.between = nil
	wantCode(t, err, "handover.not-empty")
}

// Proves: GIT-93, GIT-94, HANDOVER-4
func TestInterruptPush(t *testing.T) {
	t.Parallel()
	var none []string
	other := startServer(t)
	want := mustPush(t, other.repository(), first(&none))
	died := errors.New("the process was killed")

	t.Run("between the commit and the push", func(t *testing.T) {
		s := startServer(t)
		var known []string
		p := first(&known)
		keep := p.Announce
		p.Announce = func(commit string) error { return errors.Join(keep(commit), died) }
		if _, err := s.repository().Push(t.Context(), p); !errors.Is(err, died) || s.head() != "" || len(known) != 1 {
			t.Fatalf("%v, %v, %s", err, known, s.head())
		}
		if commit := mustPush(t, s.repository(), first(&known)); commit != want || s.head() != want {
			t.Errorf("got %s, want %s", commit, want)
		}
	})
	t.Run("the answer of the push is lost", func(t *testing.T) {
		s := startServer(t)
		s.cut = func(r *http.Request) bool {
			return r.Method == http.MethodPost && strings.Contains(r.URL.Path, "git-receive-pack")
		}
		var known []string
		if commit := mustPush(t, s.repository(), first(&known)); commit != want || len(known) != 1 || s.head() != want {
			t.Errorf("got %s, announced %v", commit, known)
		}
	})
	t.Run("killed after the push", func(t *testing.T) {
		s := startServer(t)
		ctx, stop := context.WithCancelCause(t.Context())
		s.cut = func(r *http.Request) bool {
			return r.Method == http.MethodPost && strings.Contains(r.URL.Path, "git-receive-pack")
		}
		s.after = func() { stop(died) }
		var known []string
		if _, err := s.repository().Push(ctx, first(&known)); !errors.Is(err, died) {
			t.Fatal(err)
		}
		s.cut = nil
		s.person("later.txt", "somebody goes on")
		s.pushes = 0
		if commit := mustPush(t, s.repository(), first(&known)); commit != s.head() || s.pushes != 0 || len(known) != 1 {
			t.Errorf("got %s after %d pushes, announced %v", commit, s.pushes, known)
		}
	})
}

// The server was lost, and another one stands in its place. What people changed goes there from the copy, with its history.
//
// Proves: COPIES-10, GIT-91, GIT-92
func TestPushOnTopOfTheCopy(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	lost := startServer(t)
	var none []string
	oldest := mustPush(t, lost.repository(), first(&none))
	lost.person("a/common/one/x.yaml", "own: changed")
	copied := lost.head()
	copies, err := git.InitKept(ctx, filepath.Join(t.TempDir(), "copies"), "sha1")
	if err != nil {
		t.Fatal(err)
	}
	err = lost.repository().Fetch(ctx, nil, "", func(commit string, from *git.Repo) error {
		return errors.Join(git.Copy(ctx, from, copies, []string{commit}, nil), copies.SetTags(ctx, map[string]string{"base": commit}))
	})
	if err != nil {
		t.Fatal(err)
	}
	captured := lost.files()
	again := func(known *[]string) Push {
		p := first(known)
		base := fstest.MapFS{}
		for name, text := range captured {
			base[name] = &fstest.MapFile{Data: []byte(text), Mode: map[bool]fs.FileMode{true: 0o755}[name == "tool.sh"]}
		}
		p.Base, p.Copy, p.Copies, p.First = base, copied, copies, true
		p.Parts["a/common/one"] = map[string][]byte{"a/common/one/x.yaml": []byte("own: changed")}
		return p
	}

	// Nothing is new, so the branch is the copy. The record has it before the server, also when the command is killed then.
	s := startServer(t)
	var known []string
	died := errors.New("the process was killed")
	p := again(&known)
	p.Announce = func(commit string) error { known = append(known, commit); return died }
	if _, err := s.repository().Push(ctx, p); !errors.Is(err, died) || s.head() != "" || !slices.Equal(known, []string{copied}) {
		t.Fatal(err, s.head(), known)
	}
	known = nil
	if commit := mustPush(t, s.repository(), again(&known)); commit != copied || s.head() != copied || !slices.Equal(known, []string{copied}) {
		t.Errorf("got %s, announced %v, the copy is %s", commit, known, copied)
	}

	// A new run adds its folder. The copy and this commit come at once, also after the command was killed in between.
	s = startServer(t)
	known = nil
	more := func(known *[]string) Push {
		p := again(known)
		p.Parts["b/common/one"] = map[string][]byte{"b/common/one/y.yaml": []byte("b: 1")}
		return p
	}
	p = more(&known)
	keep := p.Announce
	p.Announce = func(commit string) error { return errors.Join(keep(commit), died) }
	if _, err := s.repository().Push(ctx, p); !errors.Is(err, died) || s.head() != "" {
		t.Fatal(err, s.head())
	}
	commit := mustPush(t, s.repository(), more(&known))
	want := maps.Clone(captured)
	want["b/common/one/y.yaml"] = "b: 1"
	if got := s.files(); !maps.Equal(got, want) || commit != s.head() || s.pushes != 1 || known[0] != commit {
		t.Errorf("got %v after %d pushes, announced %v", got, s.pushes, known)
	}
	if history := strings.Fields(s.git(s.folder, "rev-list", "main")); !slices.Equal(history, []string{commit, copied, oldest}) {
		t.Errorf("the history is %v", history)
	}

	// Nobody knows this branch any more, but it holds exactly the content. With one more commit, people went on from the copy.
	s.pushes, known = 0, nil
	if same := mustPush(t, s.repository(), more(&known)); same != commit || s.pushes != 0 || !slices.Equal(known, []string{commit}) {
		t.Errorf("got %s after %d pushes, announced %v", same, s.pushes, known)
	}
	s.person("later.txt", "somebody goes on")
	theirs := s.head()
	known = nil
	_, err = s.repository().Push(ctx, more(&known))
	if wantCode(t, err, "git.behind"); s.head() != theirs || len(known) != 0 || !strings.HasPrefix(fail.All(err)[0].Next, "Run `bootwright capture`") {
		t.Errorf("there was an effect, or the wrong advice: %s, %v, %v", s.head(), known, err)
	}

	// The input has other content now, and on the server stands the copy. The first commit changes, adds and removes, but
	// not in the folder of a run that stands. A file can stand where a folder was.
	for _, stands := range [][]string{nil, {"a/common/one", "a/clusters/west/one/kustomization.yaml", "never/there"}} {
		s = startServer(t)
		s.git(s.folder, "fetch", "--quiet", lost.folder, copied+":refs/heads/main")
		known, p = nil, more(&known)
		p.Base = fstest.MapFS{"README.md": {Data: []byte("new")}, "tool.sh/now/a/folder": {Data: []byte("x")}, "a/common/one/x.yaml": {Data: []byte("own: new")},
			"a/common/one/more.yaml": {Data: []byte("own: more")}}
		p.Stands = stands
		commit = mustPush(t, s.repository(), p)
		want := map[string]string{"README.md": "new", "tool.sh/now/a/folder": "x", "a/common/one/x.yaml": "own: new", "a/common/one/more.yaml": "own: more", "b/common/one/y.yaml": "b: 1"}
		for name := range p.Parts["a/clusters/west/one"] {
			want[name] = string(p.Parts["a/clusters/west/one"][name])
		}
		if stands != nil {
			want["a/common/one/x.yaml"] = captured["a/common/one/x.yaml"]
			delete(want, "a/common/one/more.yaml")
		}
		if got := s.files(); !maps.Equal(got, want) || !slices.Equal(known, []string{commit}) {
			t.Errorf("with %q got %q, not %q", stands, got, want)
		}
		if history := strings.Fields(s.git(s.folder, "rev-list", "main")); !slices.Equal(history, []string{commit, copied, oldest}) {
			t.Errorf("the history is %v", history)
		}
	}

	// The server was brought back from a backup that is older than the copy.
	s = startServer(t)
	s.git(s.folder, "fetch", "--quiet", lost.folder, oldest+":refs/heads/main")
	older := errors.New("the branch is older")
	for _, first := range []bool{true, false} {
		known, p = nil, more(&known)
		p.First, p.Known = first, []string{oldest}
		p.Older = func(_ context.Context, head string) error {
			if head == oldest {
				return older
			}
			return nil
		}
		if _, err = s.repository().Push(ctx, p); !errors.Is(err, older) || s.head() != oldest || len(known) != 0 {
			t.Errorf("there was an effect: %v, %s, %v", err, s.head(), known)
		}
	}

	// The copies cannot be read. Only a branch that exists needs none.
	s = startServer(t)
	p = first(&known)
	p.NoCopy = died
	if _, err := s.repository().Push(ctx, p); !errors.Is(err, died) || s.head() != "" || len(known) != 0 {
		t.Errorf("the first push goes on without the copy: %v", err)
	}
	mustPush(t, s.repository(), first(&known))
	p.Known = known
	mustPush(t, s.repository(), p)
}

// Proves: GIT-86, GIT-94, GIT-96
func TestRefusedLogin(t *testing.T) {
	t.Parallel()
	for name, one := range map[string]struct {
		change func(*server, *Repository)
		words  string
	}{
		"the read login does not read":   {func(_ *server, r *Repository) { r.Read.File = r.Write.File }, "ls-remote"},
		"the write login does not push":  {func(_ *server, r *Repository) { r.Write = r.Read }, "403"},
		"no such project":                {func(_ *server, r *Repository) { r.URL = strings.Replace(r.URL, "base", "none", 1) }, "not found"},
		"a certificate of somebody else": {func(_ *server, r *Repository) { r.Trust = nil }, "certificate"},
		"another address": {func(s *server, r *Repository) {
			s.web.Config.Handler = http.RedirectHandler("https://127.0.0.1:1/", http.StatusFound)
		}, "302"},
		"the server refuses": {func(s *server, r *Repository) {
			s.git(s.folder, "config", "receive.maxInputSize", "10")
		}, "git push"},
	} {
		t.Run(name, func(t *testing.T) {
			s := startServer(t)
			r := s.repository()
			one.change(s, r)
			var known []string
			_, err := r.Push(t.Context(), first(&known))
			wantCode(t, err, "git.refused", one.words)
			if s.head() != "" {
				t.Error("something was pushed")
			}
		})
	}
}

// Proves: HANDOVER-6, SECRETS-75
func TestNoSecretInGit(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	var known []string
	p := first(&known)
	p.Parts["b"] = map[string][]byte{"b/y.yaml": []byte("apiVersion: v1\nkind: Secret\nmetadata:\n  name: x\n")}
	_, err := s.repository().Push(t.Context(), p)
	wantCode(t, err, "secrets.in-git", "b/y.yaml")
	if s.head() != "" || len(known) > 0 {
		t.Error("something was pushed")
	}
}

// Proves: GIT-89
func TestChanges(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	r := s.repository()
	var known []string
	p := first(&known)
	mustPush(t, r, p)
	s.person("README.md", "changed on the server")
	_, branch, err := r.Look(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	base := p.Base.(fstest.MapFS)
	base["gone.txt"] = &fstest.MapFile{Data: []byte("x")}
	changes, err := Changes(base, branch)
	if err != nil {
		t.Fatal(err)
	}
	want := []git.Change{{Path: "README.md", Data: []byte("changed on the server")},
		{Path: "a/clusters/west/one/kustomization.yaml", Data: []byte("kind: Kustomization")}, {Path: "gone.txt", Remove: true}}
	if !slices.EqualFunc(changes, want, func(a, b git.Change) bool {
		return a.Path == b.Path && string(a.Data) == string(b.Data) && a.Remove == b.Remove && a.Executable == b.Executable
	}) {
		t.Errorf("got %+v", changes)
	}
	for _, c := range changes {
		if c.Remove {
			delete(base, c.Path)
		} else {
			base[c.Path] = &fstest.MapFile{Data: c.Data}
		}
	}
	if changes, err = Changes(base, branch); err != nil || len(changes) > 0 {
		t.Errorf("after the changes: %+v, %v", changes, err)
	}
	if changes, err = Changes(nil, branch); err != nil || len(changes) != 4 {
		t.Errorf("without a folder: %+v, %v", changes, err)
	}
}
