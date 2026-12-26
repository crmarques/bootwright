package build

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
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
	"runtime"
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
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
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
var files = sync.OnceValues(func() (fstest.MapFS, error) {
	files := fstest.MapFS{"extensions/demo/lib/root": {Data: []byte(lab.base + "/worlds")}}
	return files, errors.Join(copyTo(files, bootwright.Files, "apis"), copyTo(files, bootwright.Files, "runtime"), copyTo(files, os.DirFS("testdata/build"), "."))
})

func copyTo(into fstest.MapFS, from fs.FS, folder string) error {
	return fs.WalkDir(from, folder, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(from, name)
		into[name] = &fstest.MapFile{Data: data, Mode: 0o644}
		return err
	})
}

// program finds a tool of this host.
func program(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	for _, root := range []string{"../..", "../../../.."} { // this checkout, and the main one of a worktree
		if found, _ := filepath.Glob(filepath.Join(root, ".cache", "e2e-tools", "*", name)); len(found) > 0 {
			return filepath.Abs(found[len(found)-1])
		}
	}
	return "", fmt.Errorf("these tests need the program `%s` in PATH or in .cache/e2e-tools", name)
}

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

// world is one environment: a context, an input repository, the things that the made-up product makes, a web server for
// media and Git, and one Kubernetes API per cluster.
type world struct {
	testing.TB
	core
	apis map[string]*kubetest.Server
	web  *httptest.Server

	mu    sync.Mutex
	seen  map[string]string // by cluster, the id of the one whose objects its API has
	forge bool              // the add-on of the Git server is there
}

// newWorld gives an environment in which nothing is built.
func newWorld(t testing.TB) *world {
	t.Helper()
	w := &world{TB: t, core: core{name: fmt.Sprintf("world-%d", lab.worlds.Add(1))}, apis: map[string]*kubetest.Server{}, seen: map[string]string{}}
	t.Cleanup(func() {
		if broken := w.lines("broken"); len(broken) > 0 {
			t.Error(strings.Join(broken, "\n"))
		}
	})
	for _, folder := range []string{"things", "scars", "last", "git/teams", "input"} {
		w.must(os.MkdirAll(w.path(folder), 0o755))
	}
	w.web = httptest.NewUnstartedServer(http.HandlerFunc(w.serve))
	w.web.Config.ErrorLog = log.New(io.Discard, "", 0)
	w.web.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		v := w.value("Secret/media-tls")
		pair, err := tls.X509KeyPair(v.Parts["tls.crt"], v.Parts["tls.key"])
		return &tls.Config{Certificates: []tls.Certificate{pair}}, err
	}}
	w.web.StartTLS()
	t.Cleanup(w.web.Close)

	w.git(w.path(), "init", "--quiet", "--bare", "--initial-branch=main", "empty.git")
	w.git(w.path("empty.git"), "config", "http.receivepack", "true")
	w.must(os.CopyFS(w.path("git/teams/shared.git"), os.DirFS(w.path("empty.git"))))
	w.must(os.WriteFile(w.path("system.iso"), []byte("image"), 0o600))
	for name, address := range map[string]string{"host-store-01": "02:00:00:00:01:01", "host-store-02": "02:00:00:00:01:02", "host-hub-01": "02:00:00:00:02:01"} {
		w.put("machine/"+name, in{"owner": nil, "nativeID": random(), "macAddresses": []string{address}, "power": "off", "medium": nil, "disk": nil})
	}
	w.put("cluster/other", in{"owner": nil, "id": random(), "members": []string{}, "labels": nil})

	w.git(w.path("input"), "init", "--quiet", "--initial-branch=main")
	w.input()

	c, err := w.store().Init(t.Context(), w.name, w.path("input"))
	w.must(err)
	about := in{"id": c.ID, "records": w.path("store/contexts", w.name, "records"), "into": []string{"Secret/user-key", "Secret/forge-token"}}
	logins := map[string]string{}
	for _, name := range []string{"hub", "west", "other"} {
		w.apis[name] = kubetest.Start(t)
		w.apis[name].Before = func(string, kube.Ref) *kubetest.Refusal { return w.arrive(name) }
		logins[name] = string(w.apis[name].Kubeconfig)
	}
	w.arrive("other")
	about["kubeconfigs"] = logins
	w.save(w.path("about"), about)
	w.set(map[string]map[string]string{
		"hardware":      {"username": "admin", "password": "a-password-of-the-hardware"},
		"other-login":   {"kubeconfig": logins["other"]},
		"outside-read":  {"token": "a-token-that-reads"},
		"outside-write": {"username": "writer", "password": "a-password-that-writes"},
	})
	return w
}

// random gives an id that is another one in each world.
func random() string {
	id := make([]byte, 16)
	rand.Read(id)
	return "~" + hex.EncodeToString(id)
}

func (w *world) must(err error) {
	if err != nil {
		w.Helper()
		w.Fatal(err)
	}
}

func (w *world) git(folder string, args ...string) string {
	w.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Somebody", "GIT_AUTHOR_EMAIL=somebody@example.test",
		"GIT_COMMITTER_NAME=Somebody", "GIT_COMMITTER_EMAIL=somebody@example.test"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// edit replaces one text in one file of the input. Without an old text, the file is not there.
type edit struct{ file, old, new string }

// input commits the platform of testdata with these edits, and nothing else.
func (w *world) input(edits ...edit) {
	w.Helper()
	real := strings.NewReplacer("WORLD", w.path(), "PORT", w.web.URL[strings.LastIndex(w.web.URL, ":")+1:])
	platform := os.DirFS("testdata/platform")
	w.must(fs.WalkDir(platform, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(platform, name)
		w.must(err)
		text, path := string(data), w.path("input", name)
		for _, e := range edits {
			if e.file == name && e.old == "" {
				return missing(os.Remove(path))
			} else if e.file == name {
				if strings.Count(text, e.old) != 1 {
					w.Fatalf("%s has %q %d times", name, e.old, strings.Count(text, e.old))
				}
				text = strings.Replace(text, e.old, e.new, 1)
			}
		}
		w.must(os.MkdirAll(filepath.Dir(path), 0o755))
		return os.WriteFile(path, []byte(real.Replace(text)), 0o644)
	}))
	w.git(w.path("input"), "add", "--all")
	w.git(w.path("input"), "commit", "--quiet", "--allow-empty", "--message", "input")
}

// capture takes the branch of a repository into the input, as `bootwright capture` does.
func (w *world) capture(name, project string) {
	w.Helper()
	folder := w.path("input/gitops-repos", name)
	w.must(os.RemoveAll(folder))
	w.git(w.path(), "clone", "--quiet", w.path("git", project+".git"), folder)
	commit := w.git(folder, "rev-parse", "HEAD")
	w.must(os.RemoveAll(filepath.Join(folder, ".git")))
	r := w.record("GitRepository/" + name)
	commits, _ := r.Outputs["commits"].([]any)
	r.Outputs["commits"] = append(commits, commit)
	w.write(func(writer *store.Writer) error { return writer.Put(r) })
}

// write changes what the context has, as another command does.
func (w *world) write(edit func(*store.Writer) error) {
	w.Helper()
	writer, err := w.context().Lock("test")
	w.must(err)
	defer writer.Unlock()
	w.must(edit(writer))
}

// ring changes the keyring.
func (w *world) ring(edit func(keyring.Ring) error) {
	w.Helper()
	w.write(func(writer *store.Writer) error { return writer.ChangeKeyring(edit) })
}

// set gives values as the operator does.
func (w *world) set(values map[string]map[string]string) {
	w.Helper()
	w.ring(func(ring keyring.Ring) error {
		for name, parts := range values {
			spec, given := keyring.Spec{Type: "opaque"}, map[string][]byte{}
			for part, text := range parts {
				given[part] = []byte(text)
				switch part {
				case "token", "password":
					spec.Type = map[string]string{"token": "token", "password": "usernamePassword"}[part]
				case "kubeconfig":
					spec.Parts = []string{part}
				}
			}
			if err := ring.Set(keyring.Name(name), spec, given); err != nil {
				return err
			}
		}
		return nil
	})
}

func (w *world) context() *store.Context {
	c, err := w.store().Open(w.name)
	w.must(err)
	return c
}

func (w *world) value(name string) keyring.Value {
	c, err := w.store().Open(w.name)
	if err != nil {
		return keyring.Value{}
	}
	ring, _ := c.Keyring()
	return ring[name]
}

func (w *world) save(path string, value any) {
	w.Helper()
	data, err := json.Marshal(value)
	w.must(err)
	w.must(os.WriteFile(path, data, 0o600))
}

func thingFile(name string) string {
	return "things/" + strings.NewReplacer("/", "_", " ", "_").Replace(name)
}

// put changes a thing, as somebody else does.
func (w *world) put(name string, value in) { w.save(w.path(thingFile(name)), value) }

// change changes some fields of a thing.
func (w *world) change(name string, fields in) {
	w.Helper()
	thing := w.thing(name)
	maps.Copy(thing, fields)
	w.put(name, thing)
}

func (w *world) thing(name string) in {
	var value in
	data, err := os.ReadFile(w.path(thingFile(name)))
	if err == nil {
		err = json.Unmarshal(data, &value)
	}
	if err != nil {
		return nil
	}
	return value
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
	if w.seen[name] != id {
		w.seen[name] = id
		api := w.apis[name]
		for _, one := range api.Names() {
			if space, ok := strings.CutPrefix(one, "Namespace/"); ok {
				api.Remove(kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: space})
			}
		}
		api.Put(kube.Object{"apiVersion": "v1", "kind": "Namespace", "metadata": in{"name": "kube-system"}})
	}
	if name == "hub" { // the Git server and its projects stand in the namespace of its add-on
		there := slices.Contains(w.apis[name].Names(), "Namespace/forge-system")
		if w.forge && !there {
			things, err := filepath.Glob(w.path("things/project_platform_*"))
			for _, path := range append(things, w.path(thingFile("git/forge")), w.path("git/platform")) {
				err = errors.Join(err, os.RemoveAll(path))
			}
			if err != nil {
				w.Error(err)
			}
		}
		w.forge = there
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
		_ = json.NewEncoder(log).Encode(in{"time": time.Now().UTC().Format("2006-01-02T15:04:05-07:00"), "client": "192.0.2.1", "method": r.Method,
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
	backend, err := gitBackend()
	if err != nil {
		http.Error(answer, err.Error(), http.StatusInternalServerError)
		return
	}
	(&cgi.Handler{Path: backend, Stderr: io.Discard, Env: []string{"GIT_PROJECT_ROOT=" + w.path("git"), "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=somebody",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}}).ServeHTTP(answer, r)
}

var gitBackend = sync.OnceValues(func() (string, error) {
	path, err := exec.Command("git", "--exec-path").Output()
	return filepath.Join(strings.TrimSpace(string(path)), "git-http-backend"), err
})
