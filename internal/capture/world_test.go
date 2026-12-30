package capture

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/cut"
)

// childName is a variable of the environment. With it, the test program is a `capture` that ends itself in the middle.
const childName = "BOOTWRIGHT_CAPTURE_TEST"

// base is a folder in memory for all worlds.
var base string

func TestMain(m *testing.M) {
	build.Pause, build.Settle = 20*time.Millisecond, 20*time.Millisecond
	if text := os.Getenv(childName); text != "" {
		os.Exit(child(text))
	}
	if code, ran := buildtest.Apart(); ran {
		os.Exit(code)
	}
	var err error
	if base, err = os.MkdirTemp("/dev/shm", "bootwright-capture-"); err != nil {
		fmt.Fprintln(os.Stderr, "these tests need a folder in memory:", err)
		os.Exit(1)
	}
	buildtest.KeepCompiled(base)
	code := m.Run()
	os.RemoveAll(base)
	os.Exit(code)
}

// product gives a build whose only product is the made-up one of internal/build.
var product = sync.OnceValues(func() (fstest.MapFS, error) {
	files, err := buildtest.Files(base + "/worlds")
	if err != nil {
		return nil, err
	}
	// Here a cluster keeps its version, and its `read` gives the one that it has.
	for _, change := range [][3]string{
		{"KubernetesCluster/main.py", `"KubernetesCluster.spec.version": "1.0"`, `"KubernetesCluster.spec.version": cluster.get("version", "1.0")`},
		{"KubernetesCluster/main.py", `if cluster["labels"] != labels:`, `if cluster["labels"] != labels or cluster.get("version") != call.spec["version"]:`},
		{"KubernetesCluster/main.py", `dict(cluster, labels=labels)`, `dict(cluster, labels=labels, version=call.spec["version"])`},
		{"StorageCluster/main.py", `clusterID=cluster["id"])


def create`, `clusterID=cluster["id"], declared={"StorageCluster.spec.config.release": cluster["release"],
        "StorageCluster.spec.nodes": [{"machineRef": member} for member in cluster["members"]]})


def create`},
		{"StorageCluster/implementation.yaml", "spec:\n", "spec:\n  reads:\n    - StorageCluster.spec.config.release\n    - StorageCluster.spec.nodes\n\n"},
	} {
		file := files["extensions/demo/"+change[0]]
		if file == nil || bytes.Count(file.Data, []byte(change[1])) != 1 {
			return nil, fmt.Errorf("%s of the made-up product is another one now: %s", change[0], change[1])
		}
		file.Data = bytes.Replace(file.Data, []byte(change[1]), []byte(change[2]), 1)
	}
	return files, nil
})

// core runs commands on one world, in the test itself or in a program that ends itself.
type core string

func (c core) path(parts ...string) string {
	return filepath.Join(append([]string{base, "worlds", string(c)}, parts...)...)
}

func (c core) store() store.Store {
	return store.Store{Base: c.path("store"), User: os.Getuid(), Build: "test"}
}

// work is an open command.
type work struct {
	*store.Writer
	*build.Builder
	in    Input
	mu    sync.Mutex
	notes fail.List // of the build
}

// do runs a command as the CLI does it: under the lock, with the input that is checked out.
func (c core) do(ctx context.Context, command string, use func(*work) error) error {
	about, err := c.store().Open(string(c))
	if err != nil {
		return err
	}
	files, err := product()
	kustomize, err2 := buildtest.Program("kustomize")
	helm, err3 := buildtest.Program("helm")
	if err := errors.Join(err, err2, err3); err != nil {
		return err
	}
	unpacked, err := call.Unpack(files, base+"/unpacked")
	if err != nil {
		return err
	}
	w := &work{}
	if w.Writer, err = about.Lock(command); err != nil {
		return err
	}
	defer w.Unlock()
	place := &call.Place{Context: string(c), Files: unpacked, Private: c.path("private"), Large: c.path("large"), Python: buildtest.Python(), Grace: 5 * time.Second}
	settings := build.Settings{Context: about, Command: command, Files: files, Calls: place,
		Tools: func(_ context.Context, _ *input.Object, i *definition.Implementation) (map[string]string, error) {
			tools := map[string]string{}
			for _, tool := range i.Tools {
				tools[tool.Name] = "/usr/bin/true"
			}
			return tools, nil
		},
		Render: addon.Tools{Kustomize: kustomize, Helm: helm}, Services: c.path("services"),
		Show: build.Show{Note: func(note *fail.Error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.notes = append(w.notes, note)
		}},
	}
	if command != "capture" {
		settings.Writer = w.Writer
	}
	if w.Builder, err = build.New(settings); err != nil {
		return err
	}
	defer w.Close()
	w.in.Load = func(repository fs.FS) (*input.Model, error) {
		set, err := definition.Load(files, repository)
		if err != nil {
			return nil, err
		}
		return input.Load(repository, set, build.Validate(ctx, place), plan.Order)
	}
	if w.in.Commit, w.in.Files, err = about.Input(ctx); err != nil {
		return err
	}
	if w.in.Model, err = w.in.Load(w.in.Files); err != nil {
		return err
	}
	return use(w)
}

// apply gives the units that it built.
func (c core) apply(ctx context.Context, only ...string) (built []string, err error) {
	built, _, err = c.applyAndTell(ctx, only...)
	return built, err
}

// applyAndTell also gives the notes that come while it builds.
func (c core) applyAndTell(ctx context.Context, only ...string) (built []string, notes fail.List, err error) {
	err = c.do(ctx, "apply", func(w *work) error {
		todo, err := w.Look(ctx, w.in.Commit, w.in.Files, w.in.Model, only)
		if err != nil {
			return err
		}
		for _, u := range todo.Units {
			if u.Action != plan.Skip {
				built = append(built, u.ID)
			}
		}
		w.notes = nil
		outcomes, err := w.Apply(ctx, todo)
		notes = w.notes
		return failures(outcomes, err)
	})
	return built, notes, err
}

func (c core) destroy(ctx context.Context, units ...string) error {
	return c.do(ctx, "destroy", func(w *work) error {
		records, err := w.Records()
		if err != nil {
			return err
		}
		if units == nil {
			units = slices.Collect(maps.Keys(records))
		}
		gone, err := w.LookAway(ctx, units)
		if err != nil {
			return err
		}
		return failures(w.Destroy(ctx, gone))
	})
}

// goes names what a `destroy` of a unit takes away.
func (c core) goes(ctx context.Context, unit string) (all []string, err error) {
	return all, c.do(ctx, "destroy", func(w *work) error {
		gone, err := w.LookAway(ctx, []string{unit})
		for _, g := range gone {
			all = append(all, g.ID)
		}
		return err
	})
}

func failures(outcomes []build.Outcome, err error) error {
	var all fail.List
	for _, o := range outcomes {
		if o.Err != nil {
			all = append(all, o.Err)
		}
	}
	return errors.Join(err, all.Err())
}

// capture looks, and then lets agreed do what the operator does while the question waits. Without it nothing is written.
func (c core) capture(ctx context.Context, agreed func(), only ...string) (found *Found, err error) {
	return found, c.do(ctx, "capture", func(w *work) error {
		if found, err = Look(ctx, w.Builder, w.in, only); err != nil || agreed == nil {
			return err
		}
		agreed()
		_, err = found.Write(ctx, w.Writer)
		return err
	})
}

func yes() {}

// order is the command for a child: it ends itself when Write is at this step.
type order struct {
	Base  string
	World core
	Step  int32
	Only  []string
}

var looks = []string{"git cat-file", "git config", "git for-each-ref", "git ls-tree", "git rev-parse", "git status", "git symbolic-ref"}

func child(text string) int {
	var o order
	if err := json.Unmarshal([]byte(text), &o); err != nil {
		return 1
	}
	base = o.Base
	var step atomic.Int32 // two programs of Git can run at once
	_, err := o.World.capture(context.Background(), func() {
		cut.At = func(name string) {
			if slices.Contains(looks, name) {
				return // between two of them nothing changed
			}
			if step.Add(1) == o.Step {
				fmt.Print(name)
				syscall.Kill(os.Getpid(), syscall.SIGKILL)
				select {}
			}
		}
	}, o.Only...)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// killed runs a `capture` that ends itself at a step. It gives the name of the step, or nothing when there is none.
func (w *world) killed(step int32, only ...string) string {
	w.Helper()
	text, err := json.Marshal(order{base, w.core, step, only})
	w.Must(err)
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), childName+"="+string(text))
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signal() == syscall.SIGKILL {
		return string(out)
	}
	w.Must(err)
	return ""
}

// world is a platform on which this package works.
type world struct {
	core
	*buildtest.World
}

var worlds atomic.Int32

func newWorld(t testing.TB) *world {
	t.Helper()
	w := &world{core: core(fmt.Sprintf("world-%d", worlds.Add(1)))}
	w.World = buildtest.New(t, w.path())
	buildtest.Git(w, w.path("input"), "config", "user.name", "Operator")
	buildtest.Git(w, w.path("input"), "config", "user.email", "operator@example.test")
	return w
}

// answers lets `read` of some units give this. A unit without a rule says what the product finds.
func (w *world) answers(rules ...in) { w.Save("disturb", rules) }

func answer(unit, answer string, declared in) in {
	return in{"unit": unit, "answer": answer, "outputs": in{"declared": declared}}
}

func (w *world) edit(file, old, now string) {
	w.Helper()
	data, err := os.ReadFile(w.path("input", file))
	w.Must(err)
	if strings.Count(string(data), old) != 1 {
		w.Fatalf("%s has %q %d times", file, old, strings.Count(string(data), old))
	}
	w.Must(os.WriteFile(w.path("input", file), []byte(strings.Replace(string(data), old, now, 1)), 0o644))
}

// push changes the branch of a project, as the owners of the clusters do.
func (w *world) push(project string, change func(folder string)) string {
	w.Helper()
	folder := w.TempDir()
	buildtest.Git(w, folder, "clone", "--quiet", w.path("git", project+".git"), ".")
	change(folder)
	buildtest.Git(w, folder, "add", "--all")
	buildtest.Git(w, folder, "commit", "--quiet", "--message", "change")
	buildtest.Git(w, folder, "push", "--quiet", "origin", "main")
	return buildtest.Git(w, folder, "rev-parse", "HEAD")
}

func (w *world) records() map[string]store.Record {
	w.Helper()
	records, err := w.Store().Records()
	w.Must(err)
	return records
}

// states gives them with the newest one last.
func (w *world) states() []store.State {
	w.Helper()
	states, err := w.Store().States(w.Context())
	w.Must(err)
	slices.Reverse(states)
	return states
}

// save and restore the context, the input and the Git server.
func (w *world) keep() (restore func()) {
	w.Helper()
	copied := []string{"store", "input", "git", "disturb"}
	w.answers()
	w.Must(os.MkdirAll(w.path("kept"), 0o700))
	for _, name := range copied {
		w.Must(exec.Command("cp", "--archive", w.path(name), w.path("kept")).Run())
	}
	return func() {
		w.Helper()
		for _, name := range copied {
			w.Must(os.RemoveAll(w.path(name)))
			w.Must(exec.Command("cp", "--archive", w.path("kept", name), w.path()).Run())
		}
	}
}
