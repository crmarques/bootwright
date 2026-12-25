package capture

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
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

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/cut"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// childName is a variable of the environment. With it, the test program is a `capture` that ends itself in the middle.
const childName = "BOOTWRIGHT_CAPTURE_TEST"

// base is a folder in memory for all worlds.
var base string

func TestMain(m *testing.M) {
	build.Pause = 20 * time.Millisecond
	if text := os.Getenv(childName); text != "" {
		os.Exit(child(text))
	}
	var err error
	if base, err = os.MkdirTemp("/dev/shm", "bootwright-capture-"); err != nil {
		fmt.Fprintln(os.Stderr, "these tests need a folder in memory:", err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(base)
	os.Exit(code)
}

// product gives a build whose only product is the made-up one of internal/build.
var product = sync.OnceValues(func() (fstest.MapFS, error) {
	files := fstest.MapFS{"extensions/demo/lib/root": {Data: []byte(base + "/worlds")}}
	add := func(from fs.FS, folder string) error {
		return fs.WalkDir(from, folder, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := fs.ReadFile(from, name)
			files[name] = &fstest.MapFile{Data: data, Mode: 0o644}
			return err
		})
	}
	err := errors.Join(add(bootwright.Files, "apis"), add(bootwright.Files, "runtime"), add(os.DirFS("../build/testdata/build"), "."))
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
	return files, err
})

func program(name string) string {
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	found, _ := filepath.Glob("../../.cache/e2e-tools/*/" + name)
	above, _ := filepath.Glob("../../../../.cache/e2e-tools/*/" + name) // of the main checkout
	if found = append(above, found...); len(found) == 0 {
		return name
	}
	path, _ := filepath.Abs(found[len(found)-1])
	return path
}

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
	in Input
}

// do runs a command as the CLI does it: under the lock, with the input that is checked out.
func (c core) do(ctx context.Context, command string, use func(*work) error) error {
	about, err := c.store().Open(string(c))
	if err != nil {
		return err
	}
	files, err := product()
	if err != nil {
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
	place := &call.Place{Context: string(c), Files: unpacked, Private: c.path("private"), Large: c.path("large"), Grace: 5 * time.Second}
	settings := build.Settings{Context: about, Command: command, Files: files, Calls: place,
		Tools: func(_ context.Context, _ *input.Object, i *definition.Implementation) (map[string]string, error) {
			tools := map[string]string{}
			for _, tool := range i.Tools {
				tools[tool.Name] = "/usr/bin/true"
			}
			return tools, nil
		},
		Render: addon.Tools{Kustomize: program("kustomize"), Helm: program("helm")}, Services: c.path("services"),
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
		outcomes, err := w.Apply(ctx, todo)
		return failures(outcomes, err)
	})
	return built, err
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
	w.must(err)
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), childName+"="+string(text))
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signal() == syscall.SIGKILL {
		return string(out)
	}
	w.must(err)
	return ""
}

// world is the platform of internal/build/testdata with a context, an input repository, a web server for media and Git,
// and one Kubernetes API per cluster. The made-up product keeps each real thing in a file.
type world struct {
	testing.TB
	core
	apis map[string]*kubetest.Server
	web  *httptest.Server
	mu   sync.Mutex
	seen map[string]string // by cluster, the id of the one whose objects its API has
}

var worlds atomic.Int32

func newWorld(t testing.TB) *world {
	t.Helper()
	w := &world{TB: t, core: core(fmt.Sprintf("world-%d", worlds.Add(1))), apis: map[string]*kubetest.Server{}, seen: map[string]string{}}
	for _, folder := range []string{"things", "scars", "last", "git/teams", "input"} {
		w.must(os.MkdirAll(w.path(folder), 0o755))
	}
	w.web = httptest.NewUnstartedServer(http.HandlerFunc(w.serve))
	w.web.Config.ErrorLog = log.New(io.Discard, "", 0)
	w.web.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		about, err := w.store().Open(string(w.core))
		if err != nil {
			return nil, err
		}
		ring, _ := about.Keyring()
		v := ring["Secret/media-tls"]
		pair, err := tls.X509KeyPair(v.Parts["tls.crt"], v.Parts["tls.key"])
		return &tls.Config{Certificates: []tls.Certificate{pair}}, err
	}}
	w.web.StartTLS()
	t.Cleanup(w.web.Close)

	runGit(w, w.path(), "init", "--quiet", "--bare", "--initial-branch=main", "empty.git")
	runGit(w, w.path("empty.git"), "config", "http.receivepack", "true")
	w.must(os.CopyFS(w.path("git/teams/shared.git"), os.DirFS(w.path("empty.git"))))
	w.must(os.WriteFile(w.path("system.iso"), []byte("image"), 0o600))
	for name, address := range map[string]string{"host-store-01": "02:00:00:00:01:01", "host-store-02": "02:00:00:00:01:02", "host-hub-01": "02:00:00:00:02:01"} {
		w.put("machine/"+name, in{"owner": nil, "nativeID": "native-" + name, "macAddresses": []string{address}, "power": "off", "medium": nil, "disk": nil})
	}
	w.put("cluster/other", in{"owner": nil, "id": "other", "members": []string{}, "labels": nil})

	real := strings.NewReplacer("WORLD", w.path(), "PORT", w.web.URL[strings.LastIndex(w.web.URL, ":")+1:])
	files := os.DirFS("../build/testdata/platform")
	w.must(fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, name)
		w.must(err)
		w.must(os.MkdirAll(filepath.Dir(w.path("input", name)), 0o755))
		return os.WriteFile(w.path("input", name), []byte(real.Replace(string(data))), 0o644)
	}))
	runGit(w, w.path("input"), "init", "--quiet", "--initial-branch=main")
	runGit(w, w.path("input"), "config", "user.name", "Operator")
	runGit(w, w.path("input"), "config", "user.email", "operator@example.test")
	w.commit()

	c, err := w.store().Init(t.Context(), string(w.core), w.path("input"))
	w.must(err)
	logins := map[string]string{}
	for _, name := range []string{"hub", "west", "other"} {
		w.apis[name] = kubetest.Start(t)
		w.apis[name].Before = func(string, kube.Ref) *kubetest.Refusal { return w.arrive(name) }
		logins[name] = string(w.apis[name].Kubeconfig)
	}
	w.arrive("other")
	w.save("about", in{"id": c.ID, "records": w.path("store/contexts", string(w.core), "records"), "into": []string{"Secret/user-key", "Secret/forge-token"},
		"kubeconfigs": logins})
	writer, err := c.Lock("test")
	w.must(err)
	defer writer.Unlock()
	w.must(writer.ChangeKeyring(func(ring keyring.Ring) error {
		set := func(name, kind string, parts ...string) error {
			given, names := map[string][]byte{}, []string{}
			for i := 0; i < len(parts); i += 2 {
				given[parts[i]], names = []byte(parts[i+1]), append(names, parts[i])
			}
			spec := keyring.Spec{Type: kind}
			if kind == "opaque" {
				spec.Parts = names
			}
			return ring.Set(keyring.Name(name), spec, given)
		}
		return errors.Join(set("hardware", "usernamePassword", "username", "admin", "password", "a-password-of-the-hardware"),
			set("other-login", "opaque", "kubeconfig", logins["other"]), set("outside-read", "token", "token", "a-token-that-reads"),
			set("outside-write", "usernamePassword", "username", "writer", "password", "a-password-that-writes"))
	}))
	return w
}

func (w *world) must(err error) {
	if err != nil {
		w.Helper()
		text := err.Error()
		for _, e := range fail.All(err) {
			text += "\n" + strings.Join(e.Detail, "\n")
		}
		w.Fatal(text)
	}
}

func (w *world) save(name string, value any) {
	w.Helper()
	data, err := json.Marshal(value)
	w.must(err)
	w.must(os.WriteFile(w.path(name), data, 0o600))
}

// put changes a thing, as somebody else does.
func (w *world) put(name string, value in) { w.save(thing(name), value) }

// set changes one field of a thing.
func (w *world) set(name, field string, value any) {
	w.Helper()
	about := w.thing(name)
	if about == nil {
		w.Fatalf("there is no %s", name)
	}
	about[field] = value
	w.put(name, about)
}

func thing(name string) string { return "things/" + strings.ReplaceAll(name, "/", "_") }

func (w *world) thing(name string) (value in) {
	data, err := os.ReadFile(w.path(thing(name)))
	if err != nil || json.Unmarshal(data, &value) != nil {
		return nil
	}
	return value
}

// answers lets `read` of some units give this. A unit without a rule says what the product finds.
func (w *world) answers(rules ...in) { w.save("disturb", rules) }

func answer(unit, answer string, declared in) in {
	return in{"unit": unit, "answer": answer, "outputs": in{"declared": declared}}
}

func (w *world) edit(file, old, now string) {
	w.Helper()
	data, err := os.ReadFile(w.path("input", file))
	w.must(err)
	if strings.Count(string(data), old) != 1 {
		w.Fatalf("%s has %q %d times", file, old, strings.Count(string(data), old))
	}
	w.must(os.WriteFile(w.path("input", file), []byte(strings.Replace(string(data), old, now, 1)), 0o644))
}

// commit is one of the operator.
func (w *world) commit() string {
	w.Helper()
	runGit(w, w.path("input"), "add", "--all")
	runGit(w, w.path("input"), "commit", "--quiet", "--message", "input")
	return w.head()
}

func (w *world) head() string { return runGit(w, w.path("input"), "rev-parse", "HEAD") }

// push changes the branch of a project, as the owners of the clusters do.
func (w *world) push(project string, change func(folder string)) string {
	w.Helper()
	folder := w.TempDir()
	runGit(w, folder, "clone", "--quiet", w.path("git", project+".git"), ".")
	change(folder)
	runGit(w, folder, "add", "--all")
	runGit(w, folder, "commit", "--quiet", "--message", "change")
	runGit(w, folder, "push", "--quiet", "origin", "main")
	return runGit(w, folder, "rev-parse", "HEAD")
}

func (w *world) records() map[string]store.Record {
	w.Helper()
	c, err := w.store().Open(string(w.core))
	w.must(err)
	records, err := c.Records()
	w.must(err)
	return records
}

// states gives them with the newest one last.
func (w *world) states() []store.State {
	w.Helper()
	c, err := w.store().Open(string(w.core))
	w.must(err)
	states, err := c.States(w.Context())
	w.must(err)
	slices.Reverse(states)
	return states
}

// save and restore the context, the input and the Git server.
func (w *world) keep() (restore func()) {
	w.Helper()
	copied := []string{"store", "input", "git", "disturb"}
	w.answers()
	w.must(os.MkdirAll(w.path("kept"), 0o700))
	for _, name := range copied {
		w.must(exec.Command("cp", "--archive", w.path(name), w.path("kept")).Run())
	}
	return func() {
		w.Helper()
		for _, name := range copied {
			w.must(os.RemoveAll(w.path(name)))
			w.must(exec.Command("cp", "--archive", w.path("kept", name), w.path()).Run())
		}
	}
}

// arrive is asked before each request to the API of a cluster. One that is not installed gives no answer, and one that
// was installed again is empty.
func (w *world) arrive(name string) *kubetest.Refusal {
	id, _ := w.thing("cluster/" + name)["id"].(string)
	if id == "" {
		return &kubetest.Refusal{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.seen[name] == id {
		return nil
	}
	w.seen[name] = id
	api := w.apis[name]
	for _, one := range api.Names() {
		if space, ok := strings.CutPrefix(one, "Namespace/"); ok {
			api.Remove(kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: space})
		}
	}
	api.Put(kube.Object{"apiVersion": "v1", "kind": "Namespace", "metadata": in{"name": "kube-system"}})
	if name == "hub" { // the Git server and its projects stood in this cluster
		things, err := filepath.Glob(w.path("things/project_platform_*"))
		for _, path := range append(things, w.path(thing("git/forge")), w.path("git/platform")) {
			err = errors.Join(err, os.RemoveAll(path))
		}
		if err != nil {
			w.Error(err)
		}
	}
	return nil
}

// serve answers for the artifact server, as long as it is there, and for the Git servers.
func (w *world) serve(answer http.ResponseWriter, r *http.Request) {
	if project, _, found := strings.Cut(r.URL.Path, ".git/"); found {
		w.serveGit(answer, r, strings.TrimPrefix(project, "/"))
		return
	}
	if w.thing("server/media") == nil {
		http.Error(answer, "there is no server", http.StatusServiceUnavailable)
		return
	}
	log, err := os.OpenFile(w.path("services/media/log/access.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		json.NewEncoder(log).Encode(map[string]any{"time": time.Now().UTC().Format("2006-01-02T15:04:05-07:00"), "client": "192.0.2.1", "method": r.Method,
			"path": r.URL.Path, "query": r.URL.RawQuery, "range": r.Header.Get("Range"), "status": 200, "bytes": 2}) // SERVICES-81
		log.Close()
	}
	if strings.Contains(r.URL.Path, "/report/") {
		answer.WriteHeader(http.StatusNoContent)
		return
	}
	http.ServeFile(answer, r, w.path("services/media/served", r.URL.Path))
}

func (w *world) serveGit(answer http.ResponseWriter, r *http.Request, project string) {
	_, password, _ := r.BasicAuth()
	writer, reader := w.thing("git/forge")["writer"], w.thing("project/" + project)["reader"]
	if strings.HasPrefix(project, "teams/") {
		writer, reader = "a-password-that-writes", "a-token-that-reads"
	}
	pushes := strings.Contains(r.URL.String(), "git-receive-pack")
	if password == "" || password != writer && (pushes || password != reader) {
		answer.Header().Set("WWW-Authenticate", `Basic realm="test"`)
		http.Error(answer, "HTTP Basic: Access denied", http.StatusUnauthorized)
		return
	}
	path, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		http.Error(answer, err.Error(), http.StatusInternalServerError)
		return
	}
	(&cgi.Handler{Path: strings.TrimSpace(string(path)) + "/git-http-backend", Stderr: io.Discard, Env: []string{"GIT_PROJECT_ROOT=" + w.path("git"),
		"GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=somebody", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}}).ServeHTTP(answer, r)
}

func runGit(t testing.TB, folder string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Somebody", "GIT_AUTHOR_EMAIL=somebody@example.test",
		"GIT_COMMITTER_NAME=Somebody", "GIT_COMMITTER_EMAIL=somebody@example.test"}
	out, err := cmd.CombinedOutput()
	if err != nil && args[0] != "diff" { // it says with its code that there is a difference
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
