package git

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
)

// plain runs Git as an operator would, with a fixed identity.
func plain(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(program, args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=Op", "GIT_AUTHOR_EMAIL=op@example.com", "GIT_COMMITTER_NAME=Op", "GIT_COMMITTER_EMAIL=op@example.com"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func inputRepo(t *testing.T) (*Repo, string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	plain(t, dir, "init", "-q", "-b", "main")
	put(t, dir, map[string]string{"input-files/env.yaml": "a: 1\n", "input-files/deep/er/x.yaml": "x\n", "README.md": "read\n", "other.txt": "o\n"})
	plain(t, dir, "add", "-A")
	plain(t, dir, "commit", "-qm", "one")
	r, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return r, dir
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func wantError(t *testing.T, err error, code, text string) {
	t.Helper()
	if err == nil || fail.Code(err) != code || !strings.Contains(err.Error(), text) {
		t.Fatalf("got %v, want %s with %q", err, code, text)
	}
}

// Proves: CONTEXT-1
func TestOpenRefusesWhatCannotBeAnInputRepository(t *testing.T) {
	ctx := t.Context()
	_, dir := inputRepo(t)
	bare, shallow, link, empty := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "link"), t.TempDir()
	plain(t, bare, "init", "-q", "--bare")
	plain(t, dir, "commit", "-qm", "two", "--allow-empty")
	plain(t, shallow, "clone", "-q", "--depth=1", "file://"+dir, "clone")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		empty:                             "not a git repository",
		filepath.Join(empty, "none"):      "no such file",
		filepath.Join(dir, "README.md"):   "no usable folder",
		bare:                              "no working folder",
		filepath.Join(shallow, "clone"):   "part of the history",
		filepath.Join(dir, "input-files"): "part of a repository",
	} {
		_, err := Open(ctx, path)
		wantError(t, err, "context.repository", text)
	}
	if r := must[*Repo](t)(Open(ctx, link)); r.Path() != dir {
		t.Fatal(r.Path())
	}
}

func TestHead(t *testing.T) {
	r, dir := inputRepo(t)
	if head := must[string](t)(r.Head(t.Context())); head != plain(t, dir, "rev-parse", "HEAD") {
		t.Fatal(head)
	}
	fresh := t.TempDir()
	plain(t, fresh, "init", "-q")
	if head := must[string](t)(must[*Repo](t)(Open(t.Context(), fresh)).Head(t.Context())); head != "" {
		t.Fatal(head)
	}
	put(t, dir, map[string]string{".git/refs/heads/main": strings.Repeat("1", 40) + "\n"})
	_, err := r.Head(t.Context())
	wantError(t, err, "context.repository", "cannot be read")
}

// Proves: BUILD-1
func TestUncommittedNamesEachChangeBelowTheFolders(t *testing.T) {
	r, dir := inputRepo(t)
	list := func() []string {
		names := must[[]string](t)(r.Uncommitted(t.Context(), "input-files", "gitops-repos"))
		slices.Sort(names)
		return names
	}
	put(t, dir, map[string]string{"README.md": "changed\n", "new.txt": "n"})
	if names := list(); len(names) != 0 {
		t.Fatal(names)
	}
	put(t, dir, map[string]string{"input-files/env.yaml": "a: 2\n", "input-files/new é.yaml": "n", "gitops-repos/a/b.yaml": "b", "input-files/deep/.gitignore": "*.tmp\n", "input-files/deep/x.tmp": "x"})
	plain(t, dir, "add", "input-files/new é.yaml")
	if err := os.Remove(filepath.Join(dir, "input-files/deep/er/x.yaml")); err != nil {
		t.Fatal(err)
	}
	want := []string{"gitops-repos/a/b.yaml", "input-files/deep/.gitignore", "input-files/deep/er/x.yaml", "input-files/env.yaml", "input-files/new é.yaml"}
	if names := list(); !slices.Equal(names, want) {
		t.Fatal(names)
	}
}

func TestReadGivesTheCommitAndNotTheFolder(t *testing.T) {
	r, dir := inputRepo(t)
	if err := os.Chmod(filepath.Join(dir, "input-files/deep/er/x.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, dir, map[string]string{"input-files/empty": "", "input-files/bin": "\x00\n\x01"})
	plain(t, dir, "add", "-A")
	plain(t, dir, "commit", "-qm", "two")
	head := must[string](t)(r.Head(t.Context()))
	put(t, dir, map[string]string{"input-files/env.yaml": "later\n"})
	files := must[fs.FS](t)(r.Read(t.Context(), head, "input-files", "gitops-repos"))
	if err := fstest.TestFS(files, "input-files/env.yaml", "input-files/deep/er/x.yaml", "input-files/empty", "input-files/bin"); err != nil {
		t.Fatal(err)
	}
	if data := must[[]byte](t)(fs.ReadFile(files, "input-files/env.yaml")); string(data) != "a: 1\n" {
		t.Fatalf("%q", data)
	}
	if info := must[fs.FileInfo](t)(fs.Stat(files, "input-files/deep/er/x.yaml")); info.Mode() != 0o755 {
		t.Fatal(info.Mode())
	}
	if _, err := fs.Stat(files, "README.md"); err == nil {
		t.Fatal("a file outside the folders was read")
	}
	if entries := must[[]fs.DirEntry](t)(fs.ReadDir(must[fs.FS](t)(r.Read(t.Context(), head, "addons")), ".")); len(entries) != 0 {
		t.Fatal(entries)
	}
}

// Proves: INPUT-5
func TestReadRefusesUnsafeFiles(t *testing.T) {
	r, dir := inputRepo(t)
	put(t, dir, map[string]string{"input-files/big": strings.Repeat("x", MaxFile+1), "input-files/a\nb": "x", "input-files/fits": strings.Repeat("x", MaxFile)})
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "input-files/link")); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "input-files/sub")
	put(t, sub, map[string]string{"x": "x"})
	plain(t, sub, "init", "-q")
	plain(t, sub, "add", "-A")
	plain(t, sub, "commit", "-qm", "sub")
	plain(t, dir, "add", "-A")
	plain(t, dir, "commit", "-qm", "two")
	_, err := r.Read(t.Context(), must[string](t)(r.Head(t.Context())), "input-files")
	var names []string
	for _, e := range fail.All(err) {
		if e.Code != "input.invalid" {
			t.Fatal(e)
		}
		names = append(names, e.File)
	}
	if want := []string{`"input-files/a\nb"`, "input-files/big", "input-files/link", "input-files/sub"}; !slices.Equal(names, want) {
		t.Fatalf("%q", names)
	}
}

// Proves: CAPTURE-6
func TestCommitTakesExactlyTheGivenFiles(t *testing.T) {
	ctx := t.Context()
	r, dir := inputRepo(t)
	plain(t, dir, "config", "user.name", "Ada <x> Example")
	plain(t, dir, "config", "user.email", "ada@example.com")
	put(t, dir, map[string]string{"README.md": "staged\n", "other.txt": "dirty\n", "new.txt": "untracked"})
	plain(t, dir, "add", "README.md")
	head := must[string](t)(r.Head(ctx))
	commit := must[string](t)(r.Commit(ctx, head, "Capture\n\nbody", []Change{
		{Path: "input-files/env.yaml", Data: []byte("a: 2\n")},
		{Path: "input-files/deep/er/x.yaml", Remove: true},
		{Path: "gitops-repos/apps/bin/run é", Data: []byte("no newline"), Executable: true},
		{Path: "gitops-repos/apps/empty"},
	}))
	if got := plain(t, dir, "log", "-1", "--format=%H %P %an %ae %cn %B"); got != commit+" "+head+" Ada x Example ada@example.com Ada x Example Capture\n\nbody" {
		t.Fatalf("%q", got)
	}
	if got := plain(t, dir, "-c", "core.quotePath=false", "show", "--format=", "--name-status", "--no-renames"); got != "A\tgitops-repos/apps/bin/run é\nA\tgitops-repos/apps/empty\nD\tinput-files/deep/er/x.yaml\nM\tinput-files/env.yaml" {
		t.Fatalf("%q", got)
	}
	if got := plain(t, dir, "status", "--porcelain"); got != "M  README.md\n M other.txt\n?? new.txt" {
		t.Fatalf("%q", got)
	}
	if data := must[[]byte](t)(os.ReadFile(filepath.Join(dir, "gitops-repos/apps/bin/run é"))); string(data) != "no newline" {
		t.Fatalf("%q", data)
	}
	if got := plain(t, dir, "for-each-ref", "--format=%(refname)"); got != "refs/heads/main" {
		t.Fatal(got)
	}
	// A commit that somebody made meanwhile stays.
	_, err := r.Commit(ctx, head, "late", []Change{{Path: "input-files/env.yaml", Data: []byte("a: 3\n")}})
	wantError(t, err, "context.repository", "cannot go to commit")
	if strings.Contains(err.Error(), "graft") {
		t.Fatal("the message begins with an advice about something else: ", err)
	}
	for _, path := range []string{"../x", "/x", "a/.git/config", "a\nb", `"a"`, ""} {
		if _, err := r.Commit(ctx, commit, "bad", []Change{{Path: path}}); err == nil {
			t.Fatalf("%q was accepted", path)
		}
	}
	if must[string](t)(r.Head(ctx)) != commit {
		t.Fatal("the branch moved")
	}
	plain(t, dir, "checkout", "-q", "--detach")
	_, err = r.Commit(ctx, commit, "detached", []Change{{Path: "input-files/env.yaml"}})
	wantError(t, err, "context.repository", "no branch")
}

// Proves: CONTEXT-3
func TestNoHookOfTheRepositoryRuns(t *testing.T) {
	ctx := t.Context()
	r, dir := inputRepo(t)
	ran := filepath.Join(t.TempDir(), "ran")
	for _, event := range []string{"reference-transaction", "post-merge", "post-index-change", "post-checkout"} {
		put(t, dir, map[string]string{".git/hooks/" + event: "#!/bin/sh\necho \"$0\" >> " + ran + "\n"})
		if err := os.Chmod(filepath.Join(dir, ".git/hooks", event), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	head := must[string](t)(r.Head(ctx))
	must[[]string](t)(r.Uncommitted(ctx, "input-files"))
	commit := must[string](t)(r.Commit(ctx, head, "x", []Change{{Path: "input-files/env.yaml", Data: []byte("b\n")}}))
	id := must[string](t)(r.WriteTag(ctx, "bootwright/lab/1/applied", commit, "text\n", time.Unix(1, 0)))
	if err := r.SetTags(ctx, map[string]string{"bootwright/lab/1/applied": id}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(ran); err == nil {
		t.Fatalf("a hook ran:\n%s", data)
	}
	// Hooks that a setting names cannot be left out, so such a repository is refused.
	plain(t, dir, "config", "hook.lint.event", "post-merge")
	plain(t, dir, "config", "hook.lint.command", "true")
	_, err := Open(ctx, dir)
	wantError(t, err, "context.repository", "hook.lint.command")
}

func TestTagsAndCopies(t *testing.T) {
	ctx := t.Context()
	r, dir := inputRepo(t)
	kept := must[*Repo](t)(InitKept(ctx, filepath.Join(t.TempDir(), "commits.git"), r.Format()))
	first := must[string](t)(r.Head(ctx))
	if err := Copy(ctx, r, kept, []string{first}, nil); err != nil {
		t.Fatal(err)
	}
	when := time.Unix(1700000000, 0)
	tag := func(name, commit string) string {
		id := must[string](t)(kept.WriteTag(ctx, name, commit, "State\n\nwith lines\n", when))
		if err := kept.SetTags(ctx, map[string]string{name: id}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	one := tag("bootwright/lab/1/incomplete", first)
	second := must[string](t)(r.Commit(ctx, first, "two", []Change{{Path: "input-files/env.yaml", Data: []byte("a: 2\n")}}))
	if err := Copy(ctx, r, kept, []string{second}, []string{first}); err != nil {
		t.Fatal(err)
	}
	two := tag("bootwright/lab/2/applied", second)
	tag("bootwright/lab2/1/applied", second)
	want := []Tag{{"bootwright/lab/1/incomplete", one, first, "State\n\nwith lines\n"}, {"bootwright/lab/2/applied", two, second, "State\n\nwith lines\n"}}
	if tags := must[[]Tag](t)(kept.Tags(ctx, "bootwright/lab/")); !slices.Equal(tags, want) {
		t.Fatal(tags)
	}

	// The operator threw the history away. The kept copy brings it back.
	plain(t, dir, "update-ref", "-d", "refs/heads/main")
	plain(t, dir, "reflog", "expire", "--expire=now", "--all")
	plain(t, dir, "rm", "-rq", "--cached", ".")
	plain(t, dir, "gc", "-q", "--prune=now")
	if has := must[map[string]bool](t)(r.Has(ctx, first, second)); len(has) != 0 {
		t.Fatal(has)
	}
	if err := Copy(ctx, kept, r, []string{one, two}, []string{first, second}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetTags(ctx, map[string]string{"bootwright/lab/1/incomplete": one, "bootwright/lab/2/applied": two}); err != nil {
		t.Fatal(err)
	}
	if tags := must[[]Tag](t)(r.Tags(ctx, "bootwright/")); !slices.Equal(tags, want) {
		t.Fatal(tags)
	}
	plain(t, dir, "fsck", "--strict")

	// A bundle brings everything to another repository.
	var bundle bytes.Buffer
	if err := kept.Bundle(ctx, &bundle); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "bundle")
	if err := os.WriteFile(file, bundle.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	other := must[*Repo](t)(InitKept(ctx, filepath.Join(t.TempDir(), "other.git"), r.Format()))
	if err := other.Unbundle(ctx, file); err != nil {
		t.Fatal(err)
	}
	if tags := must[[]Tag](t)(other.Tags(ctx, "bootwright/lab/")); !slices.Equal(tags, want) {
		t.Fatal(tags)
	}
	// All of a change of tags happens, or nothing.
	if err := other.SetTags(ctx, map[string]string{"bootwright/lab/1/incomplete": "", "bootwright/lab/3/applied": strings.Repeat("2", 40)}); err == nil {
		t.Fatal("a tag without an object was accepted")
	}
	if tags := must[[]Tag](t)(other.Tags(ctx, "bootwright/lab/")); !slices.Equal(tags, want) {
		t.Fatal(tags)
	}
}

func TestCopyFailsOnBothSides(t *testing.T) {
	ctx := t.Context()
	r, _ := inputRepo(t)
	kept := must[*Repo](t)(InitKept(ctx, filepath.Join(t.TempDir(), "commits.git"), r.Format()))
	if err := Copy(ctx, r, kept, []string{strings.Repeat("3", 40)}, nil); err == nil {
		t.Fatal("a commit that does not exist was copied")
	}
	wide := must[*Repo](t)(InitKept(ctx, filepath.Join(t.TempDir(), "wide.git"), "sha256"))
	wantError(t, Copy(ctx, r, wide, []string{must[string](t)(r.Head(ctx))}, nil), "context.repository", "sha256")
}

func TestCreate(t *testing.T) {
	ctx := t.Context()
	from, _ := inputRepo(t)
	head := must[string](t)(from.Head(ctx))
	dir := filepath.Join(must[string](t)(filepath.EvalSymlinks(t.TempDir())), "new")
	r := must[*Repo](t)(Create(ctx, dir, from.Format(), os.Getuid()))
	if err := Copy(ctx, from, r, []string{head}, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.FastForward(ctx, head); err != nil {
		t.Fatal(err)
	}
	if got := plain(t, dir, "status", "--porcelain", "--branch"); got != "## main" {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(dir, "input-files/env.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(ctx, filepath.Join(dir, "README.md", "x"), from.Format(), os.Getuid()); err == nil {
		t.Fatal("a repository below a file")
	}
}

// holding starts a Git that has a lock file and waits for the end of its input.
func holding(t *testing.T, ctx context.Context, r *Repo, dir string) (held string, in io.Closer, ended chan error) {
	tree := must[string](t)(r.line(t.Context(), strings.NewReader(""), "mktree"))
	read, write := io.Pipe()
	held, ended = filepath.Join(dir, "refs/tags/x.lock"), make(chan error, 1)
	go func() {
		_, err := r.git(ctx, read, "update-ref", "--stdin")
		ended <- err
	}()
	if _, err := io.WriteString(write, "start\nupdate refs/tags/x "+tree+"\nprepare\n"); err != nil {
		t.Fatal(err)
	}
	if !within(5*time.Second, func() bool { _, err := os.Stat(held); return err == nil }) {
		t.Fatal("Git takes no lock")
	}
	return held, write, ended
}

func within(limit time.Duration, is func() bool) bool {
	for end := time.Now().Add(limit); !is(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// Proves: BUILD-17
func TestInterruptLeavesNoLock(t *testing.T) {
	r, dir := inputRepo(t)
	ctx, cancel := context.WithCancel(t.Context())
	held, in, ended := holding(t, ctx, r, filepath.Join(dir, ".git"))
	cancel()
	gone := within(5*time.Second, func() bool { _, err := os.Stat(held); return err != nil })
	in.Close()
	if err := <-ended; !gone || !errors.Is(err, context.Canceled) {
		t.Fatal("the lock of Git is gone:", gone, err)
	}
}

// A Git can outlive its Bootwright. While it works, nobody takes its lock away.
func TestRecoverWaitsForAWorkingGit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kept")
	r := must[*Repo](t)(InitKept(t.Context(), path, "sha1"))
	held, in, ended := holding(t, t.Context(), r, path)
	recovered := make(chan error, 1)
	go func() { recovered <- Recover(path) }()
	select {
	case <-recovered:
		t.Fatal("Recover did not wait")
	case <-time.After(100 * time.Millisecond):
	}
	in.Close()
	<-ended
	if err := <-recovered; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(held); err == nil {
		t.Fatal("the lock is still there")
	}
}

// Proves: CAPTURE-6, BUILD-17
func TestInterruptWhileTheFilesChange(t *testing.T) {
	r, dir := inputRepo(t)
	begun := filepath.Join(t.TempDir(), "begun")
	plain(t, dir, "config", "filter.slow.clean", "cat")
	plain(t, dir, "config", "filter.slow.smudge", "touch "+begun+"; sleep 0.3; cat")
	put(t, dir, map[string]string{".git/info/attributes": "input-files/* filter=slow\n"})
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for {
			if _, err := os.Stat(begun); err == nil {
				cancel()
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	head := must[string](t)(r.Head(ctx))
	commit, err := r.Commit(ctx, head, "Capture", []Change{{Path: "input-files/env.yaml", Data: []byte("b\n")}, {Path: "input-files/new.yaml", Data: []byte("n\n")}})
	if err != nil || ctx.Err() == nil {
		t.Fatal(err, ctx.Err())
	}
	if now := must[string](t)(r.Head(t.Context())); now != commit || plain(t, dir, "status", "--porcelain") != "" {
		t.Fatal(now, plain(t, dir, "status", "--porcelain"))
	}
}

// A filter of the operator waits, for example for a server that does not answer.
//
// Proves: BUILD-17
func TestInterruptOfAFilterThatHangs(t *testing.T) {
	defer func(old time.Duration) { grace = old }(grace)
	grace = 500 * time.Millisecond
	r, dir := inputRepo(t)
	begun := filepath.Join(t.TempDir(), "begun")
	plain(t, dir, "config", "filter.slow.clean", "cat")
	plain(t, dir, "config", "filter.slow.smudge", "touch "+begun+"; exec sleep 60")
	put(t, dir, map[string]string{".git/info/attributes": "input-files/* filter=slow\n"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		_, err := r.Commit(ctx, must[string](t)(r.Head(t.Context())), "Capture", []Change{{Path: "input-files/env.yaml", Data: []byte("b\n")}})
		ended <- err
	}()
	if !within(10*time.Second, func() bool { _, err := os.Stat(begun); return err == nil }) {
		t.Fatal("the filter never began")
	}
	cancel()
	select {
	case err := <-ended:
		wantError(t, err, "context.repository", "after the interrupt")
	case <-time.After(20 * time.Second):
		t.Fatal("Git goes on after the interrupt")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git/index.lock")); err == nil {
		t.Fatal("Git left its lock")
	}
}

// An interrupt while Git moves the tags could leave a lock file in the repository of the operator.
//
// Proves: BUILD-17
func TestTagsMoveAlsoAfterAnInterrupt(t *testing.T) {
	r, _ := inputRepo(t)
	id := must[string](t)(r.WriteTag(t.Context(), "x", must[string](t)(r.Head(t.Context())), "m\n", time.Now()))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.SetTags(ctx, map[string]string{"x": id}); err != nil {
		t.Fatal(err)
	}
}

// btrfs leaves a tag out of a list when it gets a new name meanwhile. So the change waits for each reader, but not for
// ever.
//
// Proves: CONTEXT-13
func TestTagsMoveWhileNobodyListsThem(t *testing.T) {
	defer func(old time.Duration) { patience = old }(patience)
	path := filepath.Join(t.TempDir(), "kept")
	r := must[*Repo](t)(InitKept(t.Context(), path, "sha1"))
	tags := map[string]string{"x": must[string](t)(r.line(t.Context(), strings.NewReader(""), "mktree"))}
	reader := must[*os.File](t)(LockFolder(path, unix.LOCK_SH))
	patience = time.Minute
	ended := make(chan error, 1)
	go func() { ended <- r.SetTags(t.Context(), tags) }()
	select {
	case err := <-ended:
		t.Fatal("the change did not wait", err)
	case <-time.After(300 * time.Millisecond):
	}
	reader.Close()
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	stopped := must[*os.File](t)(LockFolder(path, unix.LOCK_SH))
	defer stopped.Close()
	patience = 100 * time.Millisecond
	if err := r.SetTags(t.Context(), tags); err != nil {
		t.Fatal(err)
	}
}

func TestAnswersAreLimitedAndCancelled(t *testing.T) {
	r, _ := inputRepo(t)
	if err := r.stream(t.Context(), nil, &limited{w: &bytes.Buffer{}, left: 10}, "cat-file", "-p", "HEAD"); err != errTooLarge {
		t.Fatal("an answer above the limit was accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Head(ctx); err != context.Canceled {
		t.Fatal(err)
	}
}
