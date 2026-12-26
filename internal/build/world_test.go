package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

// childName is a variable of the environment. With it, the test program is a core that a test can kill: it runs one
// command on a world.
const childName = "BOOTWRIGHT_BUILD_TEST"

func TestMain(m *testing.M) {
	Pause = 20 * time.Millisecond
	if text := os.Getenv(childName); text != "" {
		os.Exit(child(text))
	}
	if code, ran := apart(); ran {
		os.Exit(code)
	}
	base, err := os.MkdirTemp("/dev/shm", "bootwright-build-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "these tests need a folder in memory:", err)
		os.Exit(1)
	}
	lab.base = base
	code := m.Run()
	os.RemoveAll(base)
	os.Exit(code)
}

// apart runs these tests again in a process space of their own, when the host allows that. internal/call looks at every
// process that it can see, twice in each call: on a host with many of them, that is a quarter of all work here.
func apart() (code int, ran bool) {
	space := []string{"--map-current-user", "--pid", "--fork", "--mount-proc", "--kill-child"}
	if os.Getpid() == 1 || exec.Command("unshare", append(space, "true")...).Run() != nil {
		return 0, false
	}
	cmd := exec.Command("unshare", slices.Concat(space, os.Args)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // that of this thread
	runtime.LockOSThread()
	err := cmd.Run()
	if cmd.ProcessState == nil {
		fmt.Fprintln(os.Stderr, err)
		return 1, true
	}
	return cmd.ProcessState.ExitCode(), true
}

// lab is what all worlds share.
var lab struct {
	base   string // a folder in memory
	worlds atomic.Int64
}

// files gives the files of a build whose only product is the made-up one of testdata.
var files = sync.OnceValues(func() (fstest.MapFS, error) { return buildtest.Files(lab.base + "/worlds") })

var program = buildtest.Program

// core runs commands on one world, in the test itself or in a program that a test can kill.
type core struct {
	name  string
	show  Show
	tools error // no program can be had
}

func (c core) path(parts ...string) string {
	return filepath.Join(append([]string{lab.base, "worlds", c.name}, parts...)...)
}

func (c core) store() store.Store {
	return store.Store{Base: c.path("store"), User: os.Getuid(), Build: "test"}
}

// report is what a command gave.
type report struct {
	Outcomes []Outcome
	Notes    fail.List
	Error    string // of the whole command
	Code     string
}

// open gives the builder of a command, and what ends it.
func (c core) open(command string) (*Builder, func(), error) {
	about, err := c.store().Open(c.name)
	if err != nil {
		return nil, nil, err
	}
	build, err := files()
	kustomize, err2 := program("kustomize")
	helm, err3 := program("helm")
	if err := errors.Join(err, err2, err3); err != nil {
		return nil, nil, err
	}
	unpacked, err := call.Unpack(build, lab.base+"/unpacked")
	if err != nil {
		return nil, nil, err
	}
	w, err := about.Lock(command)
	if err != nil {
		return nil, nil, err
	}
	b, err := New(Settings{
		Context: about, Writer: w, Command: command, Files: build,
		Calls: &call.Place{Context: c.name, Files: unpacked, Private: c.path("private"), Large: c.path("large"), Grace: 5 * time.Second},
		Tools: func(_ context.Context, o *input.Object, i *definition.Implementation) (map[string]string, error) {
			tools := map[string]string{}
			for _, tool := range i.Tools {
				tools[tool.Name] = c.path("tools", o.Name)
			}
			return tools, c.tools
		},
		Render: addon.Tools{Kustomize: kustomize, Helm: helm}, Services: c.path("services"), Show: c.show,
	})
	if err != nil {
		w.Unlock()
		return nil, nil, err
	}
	return b, func() { b.Close(); w.Unlock() }, nil
}

// run is one command as the CLI does it. Without units, it takes all.
func (c core) run(ctx context.Context, command string, units ...string) (r report) {
	stop := func(err error) report {
		r.Error, r.Code = err.Error(), fail.Code(err)
		return r
	}
	var mu sync.Mutex
	c.show.Note = func(e *fail.Error) { mu.Lock(); r.Notes = append(r.Notes, e); mu.Unlock() }
	b, end, err := c.open(command)
	if err != nil {
		return stop(err)
	}
	defer end()
	if command == "destroy" {
		if len(units) == 0 {
			units = slices.Collect(maps.Keys(b.records))
		}
		units = slices.DeleteFunc(units, func(unit string) bool { _, known := b.records[unit]; return !known })
		gone, err := b.LookAway(ctx, units)
		if err != nil {
			return stop(err)
		}
		if r.Outcomes, err = b.Destroy(ctx, gone); err != nil {
			return stop(err)
		}
		return r
	}
	work, err := look(ctx, b, units...)
	if err != nil {
		return stop(err)
	}
	r.Notes = append(r.Notes, work.Notes...)
	if command == "plan" {
		for _, u := range work.Units {
			r.Outcomes = append(r.Outcomes, Outcome{Unit: u.ID, Done: u.Action == plan.Skip, Log: string(u.Action)})
		}
		return r
	}
	tools, named := b.Tools, work.Users()
	b.Tools = func(ctx context.Context, o *input.Object, i *definition.Implementation) (map[string]string, error) {
		if len(i.Tools) > 0 && !slices.ContainsFunc(named, func(u User) bool { return u.Object.ID() == o.ID() }) { // CONTROLLER-84
			_ = os.WriteFile(c.path("broken"), []byte("it uses the programs of "+o.ID()+", and `plan` does not name them\n"), 0o600)
		}
		return tools(ctx, o, i)
	}
	before, _ := os.ReadFile(c.path("effects"))
	r.Outcomes, err = b.Apply(ctx, work)
	after, _ := os.ReadFile(c.path("effects"))
	for effect := range strings.Lines(string(after[len(before):])) {
		for _, u := range work.Units { // SAFETY-86, SAFETY-88
			what, its := strings.CutPrefix(effect, u.ID+" ")
			removes := its && strings.HasPrefix(what, "remove: ")
			again := removes || its && strings.HasPrefix(what, "create: ")                        // a cluster that is built starts its complete members
			empty := strings.HasPrefix(u.ID, "ArtifactServer/") || strings.HasPrefix(u.ID, "Git") // nothing gets lost with it
			if again && u.Action == plan.Complete || removes && len(u.Loses) == 0 && !empty {
				_ = os.WriteFile(c.path("broken"), []byte("the question called it "+string(u.Action)+" without a loss, and then: "+effect), 0o600)
			}
		}
	}
	if err != nil {
		return stop(err)
	}
	return r
}

// look gives what `apply` would do.
func look(ctx context.Context, b *Builder, units ...string) (*Work, error) {
	s, err := present(ctx, b)
	if err != nil {
		return nil, err
	}
	return b.Look(ctx, s.commit, s.files, s.model, units)
}

// present reads the input.
func present(ctx context.Context, b *Builder) (*source, error) {
	commit, repository, err := b.Context.Input(ctx)
	if err != nil {
		return nil, err
	}
	set, err := definition.Load(b.Files, repository)
	if err != nil {
		return nil, err
	}
	model, err := input.Load(repository, set, plan.Order)
	return &source{commit, repository, model}, err
}

// order is the command for a child.
type order struct {
	Base, World, Command string
	Units                []string
}

func child(text string) int {
	var o order
	if err := json.Unmarshal([]byte(text), &o); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	lab.base = o.Base
	c := core{name: o.World}
	if err := errors.Join(os.WriteFile(c.path("core"), []byte(fmt.Sprint(os.Getpid())), 0o600), c.dieAfterWrites()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := json.NewEncoder(os.Stdout).Encode(c.run(context.Background(), o.Command, o.Units...)); err != nil {
		return 1
	}
	return 0
}

// world is a platform on which this package works.
type world struct {
	core
	*buildtest.World
}

// newWorld gives a world in which nothing is built.
func newWorld(t testing.TB) *world {
	t.Helper()
	w := &world{core: core{name: fmt.Sprintf("world-%d", lab.worlds.Add(1))}}
	w.World = buildtest.New(t, w.path())
	t.Cleanup(func() {
		if broken := w.lines("broken"); len(broken) > 0 {
			t.Error(strings.Join(broken, "\n"))
		}
	})
	return w
}

func (w *world) must(err error) {
	w.Helper()
	w.Must(err)
}

// edit replaces one text in one file of the input. Without an old text, the file is not there.
type edit struct{ file, old, new string }

// input commits the platform of testdata with these edits, and nothing else.
func (w *world) input(edits ...edit) {
	w.Helper()
	w.Input(func(files map[string]string) {
		for _, e := range edits {
			if text := files[e.file]; e.old == "" {
				files[e.file] = ""
			} else if strings.Count(text, e.old) != 1 {
				w.Fatalf("%s has %q %d times", e.file, e.old, strings.Count(text, e.old))
			} else {
				files[e.file] = strings.Replace(text, e.old, e.new, 1)
			}
		}
	})
}

// capture takes the branch of a repository into the input, as `bootwright capture` does.
func (w *world) capture(name, project string) {
	w.Helper()
	folder := w.path("input/gitops-repos", name)
	w.must(os.RemoveAll(folder))
	buildtest.Git(w, w.path(), "clone", "--quiet", w.path("git", project+".git"), folder)
	commit := buildtest.Git(w, folder, "rev-parse", "HEAD")
	w.must(os.RemoveAll(filepath.Join(folder, ".git")))
	r := w.record("GitRepository/" + name)
	commits, _ := r.Outputs["commits"].([]any)
	r.Outputs["commits"] = append(commits, commit)
	w.Write(func(writer *store.Writer) error { return writer.Put(r) })
}
