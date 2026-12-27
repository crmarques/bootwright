package store

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/store/git"
)

// platform is a repository as a Git server has it, with two commits.
func platform(t testing.TB) (path string, repo *git.Repo, first, second string) {
	t.Helper()
	path = must[string](t)(filepath.EvalSymlinks(t.TempDir()))
	plain(t, path, "init", "-q", "-b", "main")
	first = commitFile(t, path, "apps/a.yaml", "a: 1\n")
	second = commitFile(t, path, "apps/a.yaml", "a: 2\n")
	return path, must[*git.Repo](t)(git.Open(t.Context(), path)), first, second
}

func theCopy(t testing.TB, c *Context, name string) Copy {
	t.Helper()
	for _, one := range must[[]Copy](t)(c.Copies(t.Context())) {
		if one.Name == name {
			return one
		}
	}
	return Copy{}
}

// Proves: COPIES-1, COPIES-2
func TestCopyOnlyMovesForward(t *testing.T) {
	ctx := t.Context()
	_, c, _, _ := fixture(t)
	path, repo, first, second := platform(t)
	if list := must[[]Copy](t)(c.Copies(ctx)); len(list) != 0 || must[*git.Repo](t)(c.CopyRepository(ctx)) != nil {
		t.Fatal(list)
	}
	ok(t, c.KeepCopy(ctx, "base", "", first, repo, nil))
	ok(t, c.KeepCopy(ctx, "other", "", first, repo, nil))
	one := theCopy(t, c, "base")
	if one.Commit != first || time.Since(one.Fetched) > time.Minute || one.Failed != nil {
		t.Fatal(one)
	}
	ok(t, c.KeepCopy(ctx, "base", first, second, repo, nil))
	ok(t, c.KeepCopy(ctx, "base", second, second, nil, nil))

	plain(t, path, "checkout", "-q", "--orphan", "again")
	strange := commitFile(t, path, "apps/a.yaml", "a: 3\n")
	for commit, reason := range map[string]string{first: "does not follow", strange: "does not follow", "": "does not exist"} {
		e := wantCode(t, c.KeepCopy(ctx, "base", second, commit, repo, nil), "copies.refused", reason)
		if e.Object != "GitRepository/base" || theCopy(t, c, "base").Commit != second {
			t.Fatal(e, theCopy(t, c, "base"))
		}
		if shown := strings.Contains(e.Next, "git --git-dir"); shown != (commit != "") {
			t.Fatal("a copy of a lost repository must stay, and only another one may be deleted:", e.Next)
		}
	}
	files := must[fs.FS](t)(c.CopyFiles(ctx, second))
	if text := must[[]byte](t)(fs.ReadFile(files, "apps/a.yaml")); string(text) != "a: 2\n" {
		t.Fatalf("%s", text)
	}

	// The shown command deletes this one copy.
	e := wantCode(t, c.KeepCopy(ctx, "base", second, strange, repo, nil), "copies.refused", strange[:12])
	_, command, _ := strings.Cut(e.Next, "`sudo ")
	command, _, _ = strings.Cut(command, "`")
	if out, err := exec.Command("/usr/bin/sh", "-c", command).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v %s", command, err, out)
	}
	if gone := theCopy(t, c, "base"); gone.Commit != "" || !gone.Fetched.IsZero() || theCopy(t, c, "other").Commit != first {
		t.Fatal(gone, theCopy(t, c, "other"))
	}
	ok(t, c.KeepCopy(ctx, "base", "", strange, repo, nil))

	wantCode(t, c.KeepCopy(ctx, "new", "", "", nil, nil), "copies.refused", "does not exist")
	if one := theCopy(t, c, "new"); one.Commit != "" {
		t.Fatal(one)
	}
}

// Proves: COPIES-4
func TestFailedFetchKeepsTheCopy(t *testing.T) {
	ctx := t.Context()
	_, c, _, _ := fixture(t)
	_, repo, first, second := platform(t)
	ok(t, c.KeepCopy(ctx, "base", "", first, repo, nil))
	good := theCopy(t, c, "base")
	reason := Failure{Code: "git.refused", Message: "no answer", Detail: []string{"line"}}
	ok(t, c.KeepFailure(ctx, "base", reason))
	ok(t, c.KeepFailure(ctx, "never", reason))
	if one := theCopy(t, c, "base"); one.Commit != first || one.Fetched != good.Fetched || one.Failed == nil || one.Failed.Message != "no answer" {
		t.Fatal(one)
	}
	if one := theCopy(t, c, "never"); one.Commit != "" || !one.Fetched.IsZero() || one.Failed == nil {
		t.Fatal(one)
	}
	// What a Git leaves that was killed.
	ok(t, os.WriteFile(c.path("copies/repository.git/refs/tags/base.lock"), nil, 0o600))
	ok(t, c.KeepCopy(ctx, "base", first, second, repo, nil))
	if one := theCopy(t, c, "base"); one.Failed != nil {
		t.Fatal("the reason of an older failure stays:", one.Failed)
	}
}

// Two fetches run at once, and the one that asked first ends last.
//
// Proves: COPIES-2, COPIES-3
func TestTheNewerOfTwoFetchesStays(t *testing.T) {
	ctx := t.Context()
	_, c, _, _ := fixture(t)
	path, repo, first, second := platform(t)
	ok(t, c.KeepCopy(ctx, "base", "", first, repo, nil))
	third := commitFile(t, path, "apps/a.yaml", "a: 3\n")
	ok(t, c.KeepCopy(ctx, "base", first, third, repo, nil))
	ok(t, c.KeepCopy(ctx, "base", first, second, repo, nil))
	ok(t, c.KeepCopy(ctx, "base", first, first, nil, nil))
	if one := theCopy(t, c, "base"); one.Commit != third {
		t.Fatal(one)
	}
	wantCode(t, c.KeepCopy(ctx, "base", third, second, repo, nil), "copies.refused", "does not follow")

	// Both were the first ones, so the later one has never heard of the newer commit.
	stale := must[string](t)(filepath.EvalSymlinks(t.TempDir()))
	plain(t, stale, "init", "-q", "-b", "main")
	plain(t, stale, "fetch", "-q", path, second)
	plain(t, stale, "reset", "-q", "--hard", second)
	behind := must[*git.Repo](t)(git.Open(ctx, stale))
	ok(t, c.KeepCopy(ctx, "base", "", second, behind, nil))
	if one := theCopy(t, c, "base"); one.Commit != third {
		t.Fatal(one)
	}
	wantCode(t, c.KeepCopy(ctx, "base", third, second, behind, nil), "copies.refused", "does not follow")

	errs := make(chan error)
	for _, name := range []string{"a", "b", "c", "d", "a", "b", "c", "d"} {
		go func() { errs <- c.KeepCopy(ctx, name, "", second, repo, nil) }()
	}
	for range 8 {
		ok(t, <-errs)
	}
	if list := must[[]Copy](t)(c.Copies(ctx)); len(list) != 5 {
		t.Fatal(list)
	}
}

// Proves: COPIES-3
func TestCopiesAndCommandsDoNotWait(t *testing.T) {
	ctx := t.Context()
	s, c, _, _ := fixture(t)
	_, repo, first, second := platform(t)
	w := lock(t, c)
	ok(t, c.KeepCopy(ctx, "base", "", first, repo, nil))
	w.Unlock()

	// A fetch that hangs keeps no command away, also not the one that deletes the context.
	held := must[*os.File](t)(holdCopies(ctx, c.dir, 0))
	lock(t, c).Unlock()
	begun := time.Now()
	ok(t, s.Delete(ctx, "lab", c.ID, nil, true))
	if took := time.Since(begun); took > 10*time.Second {
		t.Fatal(took)
	}
	held.Close()
	wantCode(t, c.KeepCopy(ctx, "base", first, second, repo, nil), "cli.no-context", "was deleted")
	c = must[*Context](t)(s.Init(ctx, "lab", c.Repository))
	old := *c
	old.ID = strings.Repeat("0", 32)
	wantCode(t, old.KeepCopy(ctx, "base", "", second, repo, nil), "cli.no-context", "another one has its name")
	if list := must[[]Copy](t)(c.Copies(ctx)); len(list) != 0 {
		t.Fatal(list)
	}

	short, cancel := 100*time.Millisecond, patience
	patience = short
	defer func() { patience = cancel }()
	ok(t, c.KeepCopy(ctx, "base", "", first, repo, nil))
	held = must[*os.File](t)(holdCopies(ctx, c.dir, 0))
	defer held.Close()
	if err := c.KeepCopy(ctx, "base", first, second, repo, nil); err == nil || !strings.Contains(err.Error(), "another fetch") {
		t.Fatal(err)
	}
}

// Proves: COPIES-1
func TestCopiesHaveTheFormatOfTheServer(t *testing.T) {
	s, _, _, _ := fixture(t)
	input := must[string](t)(filepath.EvalSymlinks(t.TempDir()))
	plain(t, input, "init", "-q", "-b", "main", "--object-format=sha256")
	commitFile(t, input, "input-files/env.yaml", "a: 1\n")
	c := must[*Context](t)(s.Init(t.Context(), "wide", input))
	_, repo, first, _ := platform(t)
	ok(t, c.KeepCopy(t.Context(), "base", "", first, repo, nil))
	if one := theCopy(t, c, "base"); one.Commit != first {
		t.Fatal(one)
	}
}

// Many changes leave few packs, or each command on the copies gets slower and slower.
func TestCopiesStaySmall(t *testing.T) {
	_, c, _, _ := fixture(t)
	path, repo, _, last := platform(t)
	ok(t, c.KeepCopy(t.Context(), "base", "", last, repo, nil))
	for range 12 {
		next := commitFile(t, path, "apps/a.yaml", time.Now().String())
		ok(t, c.KeepCopy(t.Context(), "base", last, next, repo, nil))
		last = next
	}
	if packs := must[[]string](t)(filepath.Glob(c.path("copies/repository.git/objects/pack/*.pack"))); len(packs) > 6 {
		t.Fatal(len(packs))
	}
	plain(t, c.path("copies/repository.git"), "fsck", "--strict")
}

// Proves: COPIES-5, CONTEXT-15, CONTEXT-16, CONTEXT-18
func TestExportHoldsTheCopies(t *testing.T) {
	ctx := t.Context()
	_, c, _, _ := filled(t)
	_, repo, first, second := platform(t)
	none := export(t, c)
	reason := Failure{Code: "git.refused", Message: "no answer"}
	ok(t, c.KeepFailure(ctx, "never", reason))
	empty := export(t, c)
	ok(t, c.KeepCopy(ctx, "base", "", first, repo, nil))
	ok(t, c.KeepCopy(ctx, "other", "", second, repo, nil))
	ok(t, c.KeepFailure(ctx, "other", reason))
	ok(t, c.InputHas(ctx, "other", first))
	if note := c.ExportNote(); note != nil {
		t.Fatal("a copy that moved asks for an export:", note)
	}
	full := export(t, c)

	for file, names := range map[string][]string{none: nil, empty: {"never"}, full: {"base", "never", "other"}} {
		s, folder := elsewhere(t)
		got, _, err := s.Import(ctx, file, folder, passphrase, nil)
		ok(t, err)
		same(t, c, got)
		list := must[[]Copy](t)(got.Copies(ctx))
		var found []string
		for _, one := range list {
			found = append(found, one.Name)
			if want := theCopy(t, c, one.Name); file == full && (one.Commit != want.Commit || one.Input != want.Input || one.Fetched != want.Fetched || (one.Failed == nil) != (want.Failed == nil)) {
				t.Fatal(one, want)
			}
		}
		if !slices.Equal(found, names) {
			t.Fatal(found, names)
		}
		if note := got.ExportNote(); note != nil {
			t.Fatal(note)
		}
		if file == full {
			files := must[fs.FS](t)(got.CopyFiles(ctx, second))
			if text := must[[]byte](t)(fs.ReadFile(files, "apps/a.yaml")); string(text) != "a: 2\n" {
				t.Fatalf("%s", text)
			}
		}

		s, folder = elsewhere(t)
		got, _, err = s.Import(ctx, file, folder, passphrase, again(0))
		ok(t, err)
		if _, err := os.Lstat(got.path("copies")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("a rebuild takes copies:", err)
		}
	}
}

// The input has what Bootwright pushed and what `capture` took. What people push in between stays news, also below a later
// push of Bootwright.
//
// Proves: COPIES-9
func TestACopyKnowsWhatTheInputHas(t *testing.T) {
	ctx := t.Context()
	_, c, _, _ := fixture(t)
	path, repo, first, theirs := platform(t)
	third := commitFile(t, path, "apps/a.yaml", "a: 3\n")
	fourth := commitFile(t, path, "apps/a.yaml", "a: 5\n")
	wants := func(commit, input string) {
		t.Helper()
		if one := theCopy(t, c, "base"); one.Commit != commit || one.Input != input {
			t.Fatalf("%+v, not %s with %s", one, commit, input)
		}
	}
	ok(t, c.InputHas(ctx, "base", first))
	if one := theCopy(t, c, "base"); one != (Copy{}) {
		t.Fatal("there is no copy yet:", one)
	}
	ok(t, c.KeepCopy(ctx, "base", "", first, repo, []string{"announced", first}))
	wants(first, first)
	ok(t, c.KeepCopy(ctx, "base", first, theirs, repo, []string{first}))
	wants(theirs, first)
	ok(t, c.KeepFailure(ctx, "base", Failure{Code: "git.refused"}))
	wants(theirs, first)
	ok(t, c.KeepCopy(ctx, "base", theirs, third, repo, []string{first, third})) // a push on top of theirs
	wants(third, first)
	ok(t, c.InputHas(ctx, "base", theirs))
	wants(third, theirs)
	ok(t, c.KeepCopy(ctx, "base", third, third, nil, []string{first, third}))
	wants(third, third)

	// A slower fetch gives an older answer.
	ok(t, c.InputHas(ctx, "base", theirs))
	ok(t, c.KeepCopy(ctx, "base", first, theirs, repo, []string{theirs}))
	wants(third, theirs)

	// `capture` took another history, to which the copy cannot move. The copy starts again when it was deleted.
	plain(t, path, "checkout", "-q", "--orphan", "again")
	strange := commitFile(t, path, "apps/a.yaml", "a: 4\n")
	ok(t, c.InputHas(ctx, "base", strange))
	wants(third, strange)
	ok(t, c.KeepCopy(ctx, "base", third, fourth, repo, []string{fourth})) // a push on top of the old copy
	wants(fourth, fourth)
	plain(t, c.path("copies/repository.git"), "tag", "-d", "base")
	ok(t, c.KeepCopy(ctx, "base", "", third, repo, nil))
	wants(third, "")
	plain(t, c.path("copies/repository.git"), "tag", "-d", "base")
	ok(t, c.InputHas(ctx, "base", first))
	ok(t, c.KeepCopy(ctx, "base", "", strange, repo, []string{strange}))
	wants(strange, strange)
}

// Proves: COPIES-5
func TestDamagedCopies(t *testing.T) {
	ctx := t.Context()
	_, c, _, _ := filled(t)
	_, repo, first, second := platform(t)
	ok(t, c.KeepCopy(ctx, "base", "", first, repo, nil))
	ok(t, os.WriteFile(c.path("copies/state.json"), []byte("cut"), 0o600))
	_, err := c.Copies(ctx)
	e := wantCode(t, err, "context.damaged", "state.json")
	if !strings.Contains(e.Next, "bootwright context fetch") {
		t.Fatal("the servers still have what the copies hold:", e.Next)
	}
	wantCode(t, c.KeepCopy(ctx, "base", first, second, repo, nil), "context.damaged", "state.json")
	w := lock(t, c)
	wantCode(t, w.Export(ctx, filepath.Join(t.TempDir(), "file"), passphrase), "context.damaged", "state.json")
	w.Unlock()

	// The first fetch was killed after the copy, and before it wrote the time.
	ok(t, os.Remove(c.path("copies/state.json")))
	s, folder := elsewhere(t)
	got, _, err := s.Import(ctx, export(t, c), folder, passphrase, nil)
	ok(t, err)
	if one := theCopy(t, got, "base"); one.Commit != first {
		t.Fatal(one)
	}
}
