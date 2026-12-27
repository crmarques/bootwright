package cli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// withSystemd gives the host of a bench a fake `systemctl`, which only makes and removes the links.
func (b *bench) withSystemd() {
	b.t.Helper()
	links := b.root + "/etc/systemd/system/timers.target.wants/"
	write(b.t, b.root+"/usr/bin/systemctl", "#!/bin/sh\n[ ! -e '"+b.root+"/broken' ] || { echo 'no bus'; exit 1; }\nfor unit; do :; done\ncase $1 in\n"+
		"enable) mkdir -p '"+links+"' && ln -s ../any '"+links+"'$unit ;;\ndisable) rm '"+links+"'$unit ;;\nesac\n", 0o755)
	write(b.t, b.root+"/usr/bin/restorecon", "#!/bin/sh\n", 0o755)
	write(b.t, b.root+"/home/bootwright", "the program", 0o755)
	ok(b.t, errors.Join(os.MkdirAll(b.root+"/proc/self", 0o755), os.MkdirAll(b.root+"/etc/systemd/system", 0o755)))
	ok(b.t, os.Symlink(b.root+"/home/bootwright", b.root+"/proc/self/exe"))
}

// timers names the contexts with a timer. Without any, nothing else of it may be there.
func (b *bench) timers() (names []string) {
	b.t.Helper()
	links, err := filepath.Glob(b.root + "/etc/systemd/system/timers.target.wants/*")
	ok(b.t, err)
	for _, link := range links {
		names = append(names, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(link), "bootwright-copies@"), ".timer"))
	}
	if _, err := os.Lstat(b.root + "/usr/local/libexec/bootwright/bootwright"); errors.Is(err, fs.ErrNotExist) != (len(names) == 0) {
		b.t.Error("the program of the timer:", names, err)
	}
	return names
}

// Proves: COPIES-5, COPIES-6, CONTEXT-16
func TestTheTimerFollowsTheRecords(t *testing.T) {
	b := newBench(t)
	b.withSystemd()
	timers := func(after string, want ...string) {
		t.Helper()
		if got := b.timers(); !slices.Equal(got, want) {
			t.Fatalf("after %s: %v, want %v", after, got, want)
		}
	}
	c := b.context()
	put := func(c *store.Context) {
		t.Helper()
		w, commit := b.begin(c, "apply", map[string]string{"GitRepository/base": "1"})
		defer w.Unlock()
		ok(t, w.Put(store.Record{Unit: "GitRepository/base", State: store.Failed, Built: store.Source{Commit: commit, Digest: "1"},
			Error: &store.Failure{Code: "demo.failed", Message: "it is only a test"}}))
	}
	put(c)
	b.want("forget --name x --confirm demo", 2)
	timers("a command that was refused")
	file := filepath.Join(b.root, "demo.export")
	b.in("a long passphrase\n")
	b.want("export --to "+file, 0)
	timers("a command that changes the context", "demo")
	b.want("forget --name GitRepository/base --confirm demo", 0)
	timers("the last repository is gone")

	put(c)
	b.want("context fetch", 0)
	timers("a fetch", "demo")
	write(t, b.root+"/broken", "", 0o600)
	b.want("context delete --name demo --abandon --confirm demo", 0, "note copies.no-timer: ", "no bus", "next: Remove the cause that the message names, then run `bootwright context fetch --context demo`")
	timers("systemd was away", "demo")
	ok(t, os.Remove(b.root+"/broken"))
	b.want("context fetch --context demo", 2, "cli.unknown")
	timers("a fetch of a deleted context")

	again := filepath.Join(b.root, "again")
	b.in("a long passphrase\n")
	b.want("import --yes --from "+file+" --repository "+again, 0)
	timers("an import", "demo")
	b.want("context delete --name demo --abandon --confirm demo", 0)
	timers("the end of the context")
	b.in("a long passphrase\n")
	b.want("import --yes --rebuild --state 1 --from "+file+" --repository "+again, 0)
	timers("an import for a new build")

	for _, one := range commands() {
		if slices.Contains([]string{"apply", "destroy", "forget", "capture", "context take"}, one.name) && one.needs != toWrite {
			t.Error("nothing keeps the timer after", one.name)
		}
	}
}

// Proves: COPIES-1, COPIES-3, COPIES-4, COPIES-5, SAFETY-86
func TestContextFetch(t *testing.T) {
	root, err := os.MkdirTemp("/dev/shm", "bootwright-cli-")
	ok(t, err)
	t.Cleanup(func() { os.RemoveAll(root) })
	folder := root + "/worlds/demo"
	ok(t, errors.Join(os.MkdirAll(root+"/var/lib/bootwright", 0o755), os.Chmod(root+"/var/lib/bootwright", 0o700), os.MkdirAll(folder, 0o755),
		os.Symlink(root+"/var/lib/bootwright", folder+"/store")))
	files, err := buildtest.Files(root + "/worlds")
	ok(t, err)
	w := buildtest.New(t, folder)
	b := &bench{t: t, root: root, repo: folder + "/input"}
	b.Program = Program{Files: files, Render: files, Host: controller.Host{Root: root, Owner: os.Getuid()}, User: os.Getuid()}
	b.withSystemd()

	// The server of others has a certificate of the keyring, and a project with a commit.
	set, err := definition.Load(files, os.DirFS(b.repo))
	ok(t, err)
	model, err := input.Load(os.DirFS(b.repo), set)
	ok(t, err)
	specs := map[string]keyring.Spec{}
	for _, o := range model.Objects("Secret") {
		specs[o.Name], err = keyring.ParseSpec(o.Spec)
		ok(t, err)
	}
	w.Ring(func(ring keyring.Ring) error {
		_, err := ring.Generate(specs, "trust", "media-tls")
		return err
	})
	server, people := folder+"/git/teams/shared.git", t.TempDir()
	push := func(text string) string {
		write(t, people+"/apps/a.yaml", text, 0o644)
		buildtest.Git(t, people, "add", "--all")
		buildtest.Git(t, people, "commit", "--quiet", "--message", "people")
		buildtest.Git(t, people, "push", "--quiet", server, "HEAD:main")
		return buildtest.Git(t, people, "rev-parse", "HEAD")
	}
	buildtest.Git(t, people, "init", "--quiet", "--initial-branch=main")
	commit := push("a: 1\n")
	w.Write(func(writer *store.Writer) error {
		head := w.Head()
		_, err := writer.MarkApply(t.Context(), head, map[string]string{"GitRepository/shared": "1"})
		return errors.Join(err, writer.Put(store.Record{Unit: "GitRepository/shared", State: store.Done, Built: store.Source{Commit: head, Digest: "1"},
			Outputs: map[string]any{"commit": commit}}))
	})

	b.want("context use --name demo --yes", 0)
	b.want("status", 0, "GitRepository/shared", "never", "copies.old", "no fetch was good yet")
	writer, err := w.Store().Lock("apply")
	ok(t, err)
	b.want("context fetch", 0, "GitRepository/shared   "+commit[:12])
	writer.Unlock()
	if got := b.timers(); !slices.Equal(got, []string{"demo"}) {
		t.Error(got)
	}
	if out := b.want("status", 0, commit[:12]); strings.Contains(out, "copies.old") {
		t.Error(out)
	}
	second := push("a: 2\n")
	b.want("context fetch -o json", 0, `"commit": "`+second[:12]+`"`, `"repository": "GitRepository/shared"`)

	// The login is wrong, and the last good fetch was long ago.
	w.Set(map[string]map[string]string{"outside-read": {"token": "a-wrong-token"}})
	if out := b.want("context fetch", 1, "note git.refused: ", second[:12]); strings.Contains(out, "a-wrong-token") {
		t.Error(out)
	}
	state := root + "/var/lib/bootwright/contexts/demo/copies/state.json"
	text, err := os.ReadFile(state)
	ok(t, err)
	write(t, state, regexp.MustCompile(`"time": "\d{4}`).ReplaceAllString(string(text), `"time": "2020`), 0o600)
	b.want("status", 0, "copies.old", "The last good fetch was on 2020-", "git ls-remote", "(git.refused)", "Access denied")

	// Somebody stops the fetch, and has the lock that the timer needs.
	release, err := store.Store{Base: b.Host.Base()}.Exclusive(t.Context())
	ok(t, err)
	interrupted, stop := context.WithCancel(t.Context())
	stop()
	var said strings.Builder
	b.Out, b.Err = &said, &said
	if code := b.Run(interrupted, strings.Fields("context fetch")); code != exitInterrupted || strings.Contains(said.String(), "copies.no-timer") {
		t.Error(code, said.String())
	}
	release()

	b.want("context delete --name demo --abandon", 2, "This gets lost", "the copy of GitRepository/shared with its history, commit "+second[:12])
	left := b.Host.Private("demo") + "/0123456789abcdef/read"
	write(t, left, "a-login", 0o600)
	b.want("context delete --name demo --abandon --confirm demo", 0)
	if _, err := os.Lstat(left); !errors.Is(err, fs.ErrNotExist) || len(b.timers()) != 0 {
		t.Error("after the end of the context:", err, b.timers())
	}
}

// The end-to-end tests start the real program as `root` of its own namespace. It must see nothing of the systemd here.
func TestTheProgramOfTheTestsCannotChangeThisHost(t *testing.T) {
	root, err := os.MkdirTemp("/dev/shm", "bootwright-root-")
	ok(t, err)
	t.Cleanup(func() { os.RemoveAll(root) })
	ok(t, os.MkdirAll(root+"/run", 0o755))
	cmd := (&platform{T: t, root: root, program: "/usr/bin/sh"}).command("")
	cmd.Args = append(cmd.Args, "-c", "ls -A /etc/systemd/system /usr/local; touch /etc/systemd/system/seen /usr/local/seen && echo made; systemctl enable x; echo code $?")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "made\ncode 0\n") || strings.Contains(string(out), ".target") {
		t.Fatal(err, string(out))
	}
	for _, path := range []string{"/etc/systemd/system/seen", "/usr/local/seen"} {
		if _, err := os.Lstat(path); err == nil {
			t.Fatal("it changes this host:", path)
		}
	}
}
