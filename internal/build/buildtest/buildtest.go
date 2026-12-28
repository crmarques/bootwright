// Package buildtest is a platform for the tests of build, capture and cli: the made-up product `demo` and the input of
// internal/build/testdata, with the servers that this input names. The product keeps each real thing in a file, so a test
// can look at it and change it.
package buildtest

import (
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
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/kube/kubetest"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

const testdata = "../build/testdata/" // from the folder of each package that has such tests

// Files gives a build whose only product is the made-up one. Its worlds are in this folder.
func Files(worlds string) (fstest.MapFS, error) {
	files := fstest.MapFS{"extensions/demo/lib/root": {Data: []byte(worlds)}}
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
	return files, errors.Join(add(bootwright.Files, "apis"), add(bootwright.Files, "runtime"), add(os.DirFS(testdata+"build"), "."))
}

// Apart runs the tests of a package again in a process space of their own, when the host allows that. internal/call looks
// at every process that it can see, twice in each call: on a host with many of them, that is a quarter of all work.
func Apart() (code int, ran bool) {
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

const python = "BOOTWRIGHT_TEST_PYTHON"

// KeepCompiled keeps the compiled Python modules of all calls in this folder, also for the processes that a test starts.
// Each call then takes a third less time. Where no program can run from the folder, nothing changes.
func KeepCompiled(folder string) {
	path := filepath.Join(folder, "python")
	text := "#!/bin/sh\n[ \"$1 $2\" = '-I -B' ] || exit 99\nshift 2\nexec /usr/bin/python3 -I -X pycache_prefix='" + folder + "/compiled' \"$@\"\n"
	if os.WriteFile(path, []byte(text), 0o700) == nil && exec.Command(path, "-I", "-B", "-c", "").Run() == nil {
		os.Setenv(python, path)
	}
}

// Python is the program for call.Place.
func Python() string { return os.Getenv(python) }

// Program finds a tool of this host.
func Program(name string) (string, error) {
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

// Git runs one command of Git, apart from the settings of this host.
func Git(t testing.TB, folder string, args ...string) string {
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

// ID gives an id that is another one in each world.
func ID() string {
	id := make([]byte, 16)
	rand.Read(id)
	return "~" + hex.EncodeToString(id)
}

// File names the file of a thing in the folder of its world.
func File(thing string) string {
	return "things/" + strings.NewReplacer("/", "_", " ", "_").Replace(thing)
}

// Serve starts a web server with the certificate of the artifact server `media`. That one serves its folder.
func Serve(t testing.TB, certificate func() keyring.Value, handler http.HandlerFunc) *httptest.Server {
	web := httptest.NewUnstartedServer(handler)
	web.Config.ErrorLog = log.New(io.Discard, "", 0)
	web.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		parts := certificate().Parts
		pair, err := tls.X509KeyPair(parts["tls.crt"], parts["tls.key"])
		return &tls.Config{Certificates: []tls.Certificate{pair}}, err
	}}
	web.StartTLS()
	t.Cleanup(web.Close)
	return web
}

// Media answers for the artifact server `media` with this folder.
func Media(folder string, answer http.ResponseWriter, r *http.Request) {
	access, err := os.OpenFile(folder+"/log/access.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		_ = json.NewEncoder(access).Encode(map[string]any{"time": time.Now().UTC().Format("2006-01-02T15:04:05-07:00"), "client": "192.0.2.1",
			"method": r.Method, "path": r.URL.Path, "query": r.URL.RawQuery, "range": r.Header.Get("Range"), "status": 200, "bytes": 2}) // SERVICES-81
		access.Close()
	}
	if strings.Contains(r.URL.Path, "/report/") {
		answer.WriteHeader(http.StatusNoContent)
		return
	}
	http.ServeFile(answer, r, folder+"/served"+r.URL.Path)
}

// Input gives the files of the platform, by their name, for a world and its web server. change edits them as they are in
// testdata. It can be nil.
func Input(world string, web *httptest.Server, change func(files map[string]string)) (map[string]string, error) {
	files, from := map[string]string{}, os.DirFS(testdata+"platform")
	err := fs.WalkDir(from, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(from, name)
		files[name] = string(data)
		return err
	})
	if err == nil && change != nil {
		change(files)
	}
	real := strings.NewReplacer("WORLD", world, "PORT", web.URL[strings.LastIndex(web.URL, ":")+1:])
	for name, text := range files {
		files[name] = real.Replace(text)
	}
	return files, err
}

// World is one platform: a context, an input repository, the things that the made-up product makes, a web server for media
// and Git, and one Kubernetes API per cluster.
type World struct {
	testing.TB
	Folder string // its name is that of the context
	APIs   map[string]*kubetest.Server
	Web    *httptest.Server

	mu    sync.Mutex
	seen  map[string]string // by cluster, the id of the one whose objects its API has
	forge bool              // the add-on of the Git server is there
}

// New gives a world in which nothing is built.
func New(t testing.TB, folder string) *World {
	t.Helper()
	w := &World{TB: t, Folder: folder, APIs: map[string]*kubetest.Server{}, seen: map[string]string{}}
	for _, name := range []string{"things", "scars", "last", "git/teams", "input"} {
		w.Must(os.MkdirAll(w.path(name), 0o755))
	}
	w.Web = Serve(w, func() keyring.Value { return w.Value("Secret/media-tls") }, w.serve)

	Git(w, w.Folder, "init", "--quiet", "--bare", "--initial-branch=main", "empty.git")
	Git(w, w.path("empty.git"), "config", "http.receivepack", "true")
	w.Must(os.CopyFS(w.path("git/teams/shared.git"), os.DirFS(w.path("empty.git"))))
	w.Must(os.WriteFile(w.path("system.iso"), []byte("image"), 0o600))
	for name, address := range map[string]string{"host-store-01": "02:00:00:00:01:01", "host-store-02": "02:00:00:00:01:02", "host-hub-01": "02:00:00:00:02:01"} {
		w.Put("machine/"+name, map[string]any{"owner": nil, "nativeID": ID(), "macAddresses": []string{address}, "power": "off", "medium": nil, "disk": nil})
	}
	w.Put("cluster/other", map[string]any{"owner": nil, "id": ID(), "members": []string{}, "labels": nil})

	Git(w, w.path("input"), "init", "--quiet", "--initial-branch=main")
	w.Input(nil)
	c, err := w.store().Init(t.Context(), w.name(), w.path("input"))
	w.Must(err)
	logins := map[string]string{}
	for _, name := range []string{"hub", "west", "other"} {
		w.APIs[name] = kubetest.Start(t)
		w.APIs[name].Before = func(string, kube.Ref) *kubetest.Refusal { return w.Arrive(name) }
		logins[name] = string(w.APIs[name].Kubeconfig)
	}
	w.Arrive("other")
	w.Save("about", map[string]any{"id": c.ID, "records": w.path("store/contexts/" + w.name() + "/records"),
		"into": []string{"Secret/user-key", "Secret/forge-token"}, "kubeconfigs": logins})
	w.Set(map[string]map[string]string{
		"hardware":      {"username": "admin", "password": "a-password-of-the-hardware"},
		"other-login":   {"kubeconfig": logins["other"]},
		"outside-read":  {"token": "a-token-that-reads"},
		"outside-write": {"username": "writer", "password": "a-password-that-writes"},
	})
	return w
}

func (w *World) name() string { return filepath.Base(w.Folder) }

func (w *World) path(name string) string { return filepath.Join(w.Folder, name) }

func (w *World) store() store.Store {
	return store.Store{Base: w.path("store"), User: os.Getuid(), Build: "test"}
}

// Must ends the test with an error and its details.
func (w *World) Must(err error) {
	if err != nil {
		w.Helper()
		text := err.Error()
		for _, e := range fail.All(err) {
			text += "\n" + strings.Join(e.Detail, "\n")
		}
		w.Fatal(text)
	}
}

// Save writes a file of the world as JSON.
func (w *World) Save(name string, value any) {
	w.Helper()
	data, err := json.Marshal(value)
	w.Must(err)
	w.Must(os.WriteFile(w.path(name), data, 0o600))
}

// Put changes a thing, as somebody else does.
func (w *World) Put(name string, value map[string]any) { w.Save(File(name), value) }

// Change changes some fields of a thing.
func (w *World) Change(name string, fields map[string]any) {
	w.Helper()
	thing := w.Thing(name)
	if thing == nil {
		w.Fatalf("there is no %s", name)
	}
	maps.Copy(thing, fields)
	w.Put(name, thing)
}

// Thing gives a real thing, or nil.
func (w *World) Thing(name string) (value map[string]any) {
	data, err := os.ReadFile(w.path(File(name)))
	if err != nil || json.Unmarshal(data, &value) != nil {
		return nil
	}
	return value
}

// Lose takes a thing away with everything that stands on it, as a fire does.
func (w *World) Lose(name string) {
	w.Helper()
	if err := os.Remove(w.path(File(name))); !errors.Is(err, fs.ErrNotExist) {
		w.Must(err)
	}
	files, err := filepath.Glob(w.path("things/*"))
	w.Must(err)
	for _, file := range files {
		if on, _ := w.Thing(filepath.Base(file))["on"].(string); on != "" && File(on) == File(name) {
			w.Lose(filepath.Base(file))
		}
	}
}

// Input commits the platform as change leaves it. A file that change makes empty is not there.
func (w *World) Input(change func(files map[string]string)) {
	w.Helper()
	files, err := Input(w.Folder, w.Web, change)
	w.Must(err)
	for name, text := range files {
		path := w.path("input/" + name)
		w.Must(os.RemoveAll(path))
		if text != "" {
			w.Must(os.MkdirAll(filepath.Dir(path), 0o755))
			w.Must(os.WriteFile(path, []byte(text), 0o644))
		}
	}
	w.Commit()
}

// Commit is one of the operator. It gives its id.
func (w *World) Commit() string {
	w.Helper()
	Git(w, w.path("input"), "add", "--all")
	Git(w, w.path("input"), "commit", "--quiet", "--allow-empty", "--message", "input")
	return w.Head()
}

// Head gives the commit of the input that is checked out.
func (w *World) Head() string { return Git(w, w.path("input"), "rev-parse", "HEAD") }

// Store opens the context, as another command does.
func (w *World) Store() *store.Context {
	w.Helper()
	c, err := w.store().Open(w.name())
	w.Must(err)
	return c
}

// Write changes what the context has, as another command does.
func (w *World) Write(edit func(*store.Writer) error) {
	w.Helper()
	writer, err := w.Store().Lock("test")
	w.Must(err)
	defer writer.Unlock()
	w.Must(edit(writer))
}

// Ring changes the keyring.
func (w *World) Ring(edit func(keyring.Ring) error) {
	w.Helper()
	w.Write(func(writer *store.Writer) error { return writer.ChangeKeyring(edit) })
}

// Set gives values as the operator does.
func (w *World) Set(values map[string]map[string]string) {
	w.Helper()
	w.Ring(func(ring keyring.Ring) error {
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

// Value gives a value of the keyring. It is empty when there is none.
func (w *World) Value(name string) keyring.Value {
	c, err := w.store().Open(w.name())
	if err != nil {
		return keyring.Value{}
	}
	ring, _ := c.Keyring()
	return ring[name]
}

// Arrive is asked before each request to the API of a cluster. One that is not installed gives no answer, and one that was
// installed again is empty.
func (w *World) Arrive(name string) *kubetest.Refusal {
	id, _ := w.Thing("cluster/" + name)["id"].(string)
	if id == "" {
		return &kubetest.Refusal{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	api := w.APIs[name]
	if w.seen[name] != id {
		w.seen[name] = id
		for _, one := range api.Names() {
			if space, ok := strings.CutPrefix(one, "Namespace/"); ok {
				api.Remove(kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: space})
			}
		}
		api.Put(kube.Object{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "kube-system"}})
	}
	// The Git server and its projects stand in the namespace of its add-on, unless a person moved them to another cluster.
	if on := w.Thing("git/forge")["on"]; name == "hub" && (on == nil || on == "cluster/hub") {
		there := slices.Contains(api.Names(), "Namespace/forge-system")
		if w.forge && !there {
			things, err := filepath.Glob(w.path("things/project_platform_*"))
			for _, path := range append(things, w.path(File("git/forge")), w.path("git/platform")) {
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
func (w *World) serve(answer http.ResponseWriter, r *http.Request) {
	if project, _, found := strings.Cut(r.URL.Path, ".git/"); found {
		w.serveGit(answer, r, strings.TrimPrefix(project, "/"))
	} else if w.Thing("server/media") == nil {
		http.Error(answer, "there is no server", http.StatusServiceUnavailable)
	} else {
		Media(w.path("services/media"), answer, r)
	}
}

func (w *World) serveGit(answer http.ResponseWriter, r *http.Request, project string) {
	_, password, _ := r.BasicAuth()
	writer, reader := w.Thing("git/forge")["writer"], w.Thing("project/" + project)["reader"]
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
