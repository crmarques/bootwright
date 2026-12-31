package cli

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/cut"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

func ok(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(t testing.TB, path, text string, mode os.FileMode) {
	t.Helper()
	ok(t, os.MkdirAll(filepath.Dir(path), 0o755))
	ok(t, os.WriteFile(path, []byte(text), 0o600))
	ok(t, os.Chmod(path, mode))
}

// packed stands for Helm or Kustomize in a build: a program that fails, compressed, and its SHA-256.
func packed(t testing.TB) (gz []byte, sum string) {
	program := []byte("#!/bin/sh\nexit 1\n")
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	_, err := z.Write(program)
	ok(t, errors.Join(err, z.Close()))
	return out.Bytes(), fmt.Sprintf("%x  -\n", sha256.Sum256(program))
}

// bench is a controller in a folder, with the made-up products and the valid input of internal/input.
type bench struct {
	t    *testing.T
	root string
	repo string
	Program
}

func newBench(t *testing.T) *bench {
	t.Helper()
	root, err := os.MkdirTemp("/dev/shm", "bootwright-cli-") // private files of calls must be in memory
	ok(t, err)
	t.Cleanup(func() { os.RemoveAll(root) })
	b := &bench{t: t, root: root, repo: filepath.Join(t.TempDir(), "repo")}
	files := fstest.MapFS{}
	for folder, from := range map[string]fs.FS{"apis": bootwright.Files, "runtime": bootwright.Files, ".": os.DirFS("../input/testdata/build")} {
		ok(t, fs.WalkDir(from, folder, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := fs.ReadFile(from, name)
			files[name] = &fstest.MapFile{Data: data}
			if path.Base(name) == "implementation.yaml" { // that product has only descriptions
				files[path.Dir(name)+"/main.py"] = &fstest.MapFile{Data: []byte("def validate(call):\n    pass\n")}
			}
			return err
		}))
	}
	gz, sum := packed(t)
	for _, name := range []string{"helm", "kustomize"} {
		files[".cache/render/"+name+".gz"] = &fstest.MapFile{Data: gz}
		files[".cache/render/"+name+".sha256"] = &fstest.MapFile{Data: []byte(sum)}
	}
	b.Program = Program{Files: files, Render: files, Host: controller.Host{Root: b.root, Owner: os.Getuid()}, User: os.Getuid()}
	ok(t, os.MkdirAll(b.root+"/var/lib", 0o755))
	ok(t, os.Mkdir(b.Host.Base(), 0o700))
	ok(t, os.CopyFS(b.repo, os.DirFS("../input/testdata/platform")))
	b.git("init", "--quiet", "--initial-branch=main")
	b.commit()
	return b
}

func (b *bench) git(args ...string) string {
	b.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", b.repo, "-c", "maintenance.auto=false", "-c", "user.name=demo", "-c", "user.email=demo@example.test"}, args...)...)
	cmd.Env = []string{"PATH=/usr/bin", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		b.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (b *bench) commit() string {
	b.t.Helper()
	b.git("add", "--all")
	b.git("commit", "--quiet", "--message=input")
	return b.git("rev-parse", "HEAD")
}

func (b *bench) in(text string) {
	b.t.Helper()
	name := filepath.Join(b.t.TempDir(), "in")
	write(b.t, name, text, 0o600)
	f, err := os.Open(name)
	ok(b.t, err)
	b.t.Cleanup(func() { f.Close() })
	b.In = f
}

func (b *bench) run(args ...string) (code int, out, err string) {
	b.t.Helper()
	var stdout, stderr bytes.Buffer
	b.Out, b.Err = &stdout, &stderr
	code = b.Run(b.t.Context(), args)
	return code, stdout.String(), stderr.String()
}

// want runs a command line and looks for texts in what it prints, on both ways.
func (b *bench) want(line string, code int, texts ...string) string {
	b.t.Helper()
	got, out, errors := b.run(strings.Fields(line)...)
	if got != code {
		b.t.Fatalf("%s: exit code %d, want %d\n%s%s", line, got, code, out, errors)
	}
	for _, text := range texts {
		if !strings.Contains(out+errors, text) {
			b.t.Errorf("%s: no %q in\n%s%s", line, text, out, errors)
		}
	}
	return out
}

func (b *bench) context() *store.Context {
	b.t.Helper()
	b.want("context init --name demo --repository "+b.repo+" --yes", 0, "Next: Run `bootwright context use --name demo`.")
	b.want("context use --name demo --yes", 0)
	c, err := store.Store{Base: b.Host.Base(), User: b.User}.Open("demo")
	ok(b.t, err)
	return c
}

// begin takes the lock for a command, and marks the present commit with these digests.
func (b *bench) begin(c *store.Context, command string, digests map[string]string) (w *store.Writer, commit string) {
	b.t.Helper()
	w, err := c.Lock(command)
	ok(b.t, err)
	commit = b.git("rev-parse", "HEAD")
	_, err = w.MarkApply(b.t.Context(), commit, digests)
	ok(b.t, err)
	return w, commit
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	file := filepath.Join("testdata/golden", name)
	if os.Getenv("UPDATE_GOLDEN") != "" {
		write(t, file, got, 0o644)
	}
	want, err := os.ReadFile(file)
	if err != nil || got != string(want) {
		t.Errorf("%s differs (UPDATE_GOLDEN=1 writes it), %v. Got:\n%s", file, err, got)
	}
}

func TestHelp(t *testing.T) {
	b := newBench(t)
	golden(t, "help.txt", b.want("--help", 0))
	golden(t, "help-secret-set.txt", b.want("secret set --help", 0))
	golden(t, "help-explain.txt", b.want("explain -h", 0))
	if _, all, _ := b.run(); all != b.want("-h", 0) {
		t.Error("the program alone does not print the help")
	}
	b.want("context --help", 2, "there is no command `context`", "there is `context init`")
	b.want("nothing --help", 2, "there is no command `nothing`")
}

// Proves: INPUT-15, INPUT-17, INPUT-20, OUTPUT-12
func TestValidate(t *testing.T) {
	b := newBench(t)
	golden(t, "validate.txt", b.want("validate --repository "+b.repo, 0))
	b.want("validate --repository testdata/input", 0, "The input is valid.")
	effective := b.want("validate --effective --repository "+b.repo, 0, "kind: Environment", "size: 2")
	again := t.TempDir()
	for i, object := range strings.Split(effective, "---\n") {
		write(t, fmt.Sprintf("%s/input-files/%d.yaml", again, i), object, 0o644)
	}
	ok(t, os.CopyFS(again+"/gitops-repos", os.DirFS(b.repo+"/gitops-repos")))
	if twice := b.want("validate --effective --repository "+again, 0); twice != effective {
		t.Error("the effective objects are not a complete input")
	}
	write(t, b.repo+"/input-files/bad.yaml", "apiVersion: bootwright.io/v1alpha1\nkind: Machne\nmetadata:\n  name: x\nspec: {}\n", 0o644)
	b.want("validate --repository "+b.repo, 3, "error input.invalid: kind: there is no such kind. Did you mean `Machine`?", "file: input-files/bad.yaml:2")
	b.want("validate --repository /nowhere", 2, "error cli.usage: /nowhere is no folder")
	b.want("validate", 2, "error cli.no-context", "next: ")
}

func document(t *testing.T, out string) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("no JSON document: %v\n%s", err, out)
	}
	for _, name := range []string{"command", "exitCode", "result", "diagnostics"} {
		if _, there := d[name]; !there {
			t.Errorf("no %s in %s", name, out)
		}
	}
	return d
}

// Proves: OUTPUT-2, OUTPUT-12
func TestJSON(t *testing.T) {
	b := newBench(t)
	d := document(t, b.want("validate -o json --repository "+b.repo, 0))
	first := d["result"].(map[string]any)["kinds"].([]any)[0].(map[string]any)
	if first["kind"] != "AddonBinding" || first["objects"] != 5.0 || d["exitCode"] != 0.0 {
		t.Error(d)
	}
	for line, code := range map[string]int{
		"status -o json": 2, "statu -o=json": 2, "status --bad -o json": 2, "explain -o json --code x.y": 2,
	} {
		d := document(t, b.want(line, code))
		problem := d["diagnostics"].([]any)[0].(map[string]any)
		if d["exitCode"] != float64(code) || problem["severity"] != "error" || problem["code"] == "" || problem["next"] == nil {
			t.Error(line, d)
		}
	}
	b.context()
	for _, line := range []string{"status", "state list", "secret list", "context list", "logs", "extension list", "addon list", "version", "explain --code build.locked"} {
		if d := document(t, b.want(line+" -o json", 0)); d["result"] == nil {
			t.Error(line, d)
		}
	}
}

// Proves: CLI-35, SAFETY-85, SAFETY-87, CONTEXT-1, CONTEXT-6, CONTEXT-13, OUTPUT-10
func TestContexts(t *testing.T) {
	b := newBench(t)
	b.want("context list", 0, "There is no context")
	b.want("context init --name demo --repository "+b.repo, 2, "safety.no-consent", "--yes")
	if entries, _ := os.ReadDir(b.Host.Base() + "/contexts"); len(entries) > 0 {
		t.Fatal("something was made without consent")
	}
	c := b.context()
	b.want("context init --name demo --yes --repository "+b.repo, 2, "context.exists")
	b.want("context list", 0, "demo", "yes", c.ID, b.repo)
	b.want("status", 0, "Context demo", "(draft)", "Next: Run `bootwright plan`, then `bootwright apply`.")
	b.want("status --context dmo", 2, "cli.unknown", "demo")
	b.want("state list", 0, "No commit was used yet")
	b.want("apply --confirm other", 2, "safety.no-consent", "`--confirm` names the context other, but this is demo")

	w, commit := b.begin(c, "apply", map[string]string{"Machine/store-01": "x"})
	ok(t, w.Put(store.Record{Unit: "Machine/store-01", State: store.Working, Built: store.Source{Commit: commit, Digest: "y"}}))
	b.want("status", 0, "`bootwright apply` works now", "Next: Run `bootwright logs`")
	b.want("secret generate --yes", 2, "context.busy", "bootwright apply")
	w.Unlock()
	b.want("state list", 0, "incomplete", commit[:12])
	b.want("state show --state 1", 0, "Not built from this commit:", "Machine/store-01")
	b.want("state show --state 7", 2, "cli.unknown")
	b.want("status", 0, "store-01", "ended before the result")

	b.want("context delete --name demo --confirm demo", 2, "context.in-use", "Machine/store-01",
		"When the platform goes on, run `bootwright export --context demo --to <file>`", "only when nobody needs the platform")
	b.want("context delete --name demo --abandon", 2, "This gets lost", "the ownership of Machine/store-01", "safety.no-consent", "--confirm demo")
	b.want("context delete --name demo --abandon --confirm other", 2, "safety.no-consent")
	b.want("context delete --name demo --abandon --confirm demo", 0, "The context demo is deleted.")
	b.want("status", 2, "cli.no-context")
}

// Proves: CONTEXT-13
func TestStateShowNamesTheFieldsThatDiffer(t *testing.T) {
	b := newBench(t)
	file := b.repo + "/input-files/machines/store-02.yaml"
	old, err := os.ReadFile(file)
	ok(t, err)
	const machine = "Machine/store-02"
	w, first := b.begin(b.context(), "apply", map[string]string{machine: "1"})
	ok(t, w.Put(store.Record{Unit: machine, State: store.Done, Built: store.Source{Commit: first, Digest: "1"}}))
	write(t, file, strings.Replace(string(old), "sizeBytes: 480103981056", "sizeBytes: 960197124096", 1), 0o644)
	_, err = w.MarkApply(t.Context(), b.commit(), map[string]string{machine: "2"})
	ok(t, err)
	w.Unlock()
	b.want("state show --state 2", 0, machine, "spec.hardware.rootDisk.sizeBytes   480103981056   960197124096")
}

// Proves: CAPTURE-7
func TestStateShowNamesCapturedRepositories(t *testing.T) {
	b := newBench(t)
	w, built := b.begin(b.context(), "capture", map[string]string{})
	defer w.Unlock()
	ok(t, w.Put(store.Record{Unit: "GitRepository/base", State: store.Done, Built: store.Source{Commit: built, Digest: "x"}}))
	write(t, b.repo+"/gitops-repos/base/extra/one.yaml", "a: b\n", 0o644)
	_, err := w.MarkCapture(t.Context(), b.commit(), map[string]string{"GitRepository/base": "x"})
	ok(t, err)
	b.want("state show --state 2", 0, "GitRepository/base", "gitops-repos/base/", "1 files are not as it was built, for example extra/one.yaml")
	if out := b.want("state show --state 1", 0, "Every declared unit was built"); strings.Contains(out, "gitops-repos") {
		t.Error(out)
	}
}

// Proves: SECRETS-1, SECRETS-45, SECRETS-46, SECRETS-48, SECRETS-51, SECRETS-117, SECRETS-118, SECRETS-119, CLI-7
func TestSecrets(t *testing.T) {
	b := newBench(t)
	c := b.context()
	b.want("secret list", 0, "Secret/forge-token", "Secret/hardware", "missing", "generated by `apply`", "unused")
	b.in("s3cret-value\n")
	b.want("secret set --name forge-token", 2, "safety.no-consent")
	if out := b.want("secret set --name forge-token --yes", 0, "This stores the value of Secret/forge-token (token)"); strings.Contains(out, "s3cret") {
		t.Error("the value is in the output")
	}
	if out := b.want("secret reveal --name forge-token", 0); out != "s3cret-value" {
		t.Errorf("%q", out)
	}
	b.want("secret set --name forge-tokn --yes", 2, "input.unknown-reference", "did you mean forge-token?")

	user, password := filepath.Join(b.root, "user"), filepath.Join(b.root, "password")
	write(t, user, "admin\n", 0o600)
	write(t, password, "hunter2-hunter2\n", 0o600)
	b.want("secret set --name hardware --yes --part password --from-file "+password, 2, "secrets.value-invalid", "username")
	b.want("secret set --name hardware --yes --part password --part username --from-file "+password, 2, "each `--part` needs its own")
	b.want("secret set --name hardware --yes --part password --from-file "+password+" --part username --from-file "+user, 0)
	b.want("secret reveal --name hardware", 2, "choose one with `--part`: password, username")
	b.want("secret reveal --name hardware --part passwrd", 2, "cli.unknown", "password")
	if out := b.want("secret reveal --name Secret/hardware --part username", 0); out != "admin" {
		t.Errorf("%q", out)
	}
	b.want("secret set --name hardware --yes --part password --from-file /nowhere", 2, "/nowhere cannot be used")
	b.in("")
	b.want("secret set --name forge-token --yes", 2, "standard input is empty")

	b.want("secret generate --name hardware --yes", 2, "has no `generate`")
	b.want("secret generate --name media-tls --yes", 0, "media-tls", "authority")
	ring, err := c.Keyring()
	ok(t, err)
	before := ring["Secret/media-tls"].Since
	b.want("secret generate --yes", 0, "Generated: ")
	b.want("secret generate --yes", 0, "Every value that has `generate` is there.")
	if ring, _ = c.Keyring(); !ring["Secret/media-tls"].Since.Equal(before) || len(ring) < 5 {
		t.Error("a value was replaced, or one is missing")
	}
}

// Proves: CONTEXT-15, CONTEXT-16, CONTEXT-17
func TestExportAndImport(t *testing.T) {
	b := newBench(t)
	w, commit := b.begin(b.context(), "apply", map[string]string{"Machine/store-01": "x"})
	w.Unlock()
	file := filepath.Join(b.root, "demo.export")
	b.In = nil
	b.want("export --to "+file, 2, "standard input cannot be read")
	b.in("a long passphrase\n")
	b.want("export --to "+file, 0, "was read back", "Next: ")
	b.in("a long passphrase\n")
	b.want("export --to "+file, 2)
	b.want("context delete --name demo --confirm demo", 0)
	again := filepath.Join(b.root, "again")
	b.in("another passphrase\n")
	b.want("import --yes --from "+file+" --repository "+again, 2, "context.export-unreadable")
	b.in("a long passphrase\n")
	b.want("import --yes --from "+file+" --repository "+again, 0, "must not work on this platform any more", "The context demo is here")
	b.want("state list --context demo", 0, commit[:12])
	b.want("import --yes --from /nowhere --repository "+again, 2, "/nowhere")

	b.want("context delete --name demo --confirm demo", 0)
	rebuild := "import --yes --rebuild --from " + file + " --repository " + again
	b.want("import --yes --state 1 --from "+file+" --repository "+again, 2, "`--state` needs `--rebuild`")
	b.want(rebuild+" --state one", 2, "must be a whole number")
	b.in("a long passphrase\n")
	b.want(rebuild, 2, "incomplete", commit[:12])
	b.in("a long passphrase\n")
	b.want(rebuild+" --state 7", 2, "cli.unknown")
	b.in("a long passphrase\n")
	if out := b.want(rebuild+" --state 1", 0, "The context demo is here, with the input of state 1, commit "+commit[:12]); strings.Contains(out, "captured") {
		t.Error(out)
	}
}

// Proves: OUTPUT-12, CONTEXT-15, CONTEXT-16
func TestWhatAnExportOrImportLeavesIsNoRefusal(t *testing.T) {
	b := newBench(t)
	w, _ := b.begin(b.context(), "apply", map[string]string{"Machine/store-01": "x"})
	w.Unlock()
	context, contexts := b.Host.Base()+"/contexts/demo", b.Host.Base()+"/contexts"
	t.Cleanup(func() { cut.At = func(string) {} })
	cut.At = func(step string) { // a folder that nobody can write stands for a full disk
		if step == "export named" {
			ok(t, os.Chmod(context, 0o500))
		}
	}
	file := filepath.Join(b.root, "demo.export")
	b.in("a long passphrase\n")
	b.want("export --to "+file, 1, file+" is there, but the context could not remember this export")
	cut.At = func(string) {}
	ok(t, os.Chmod(context, 0o700))
	for _, to := range []string{"/nowhere/demo.export", b.root + "/none/demo.export"} { // the operator named it, and nothing is left
		b.in("a long passphrase\n")
		b.want("export --to "+to, 2, "cli.usage", to+" cannot be used: no such file")
	}
	b.want("context delete --name demo --confirm demo", 0)

	again := filepath.Join(b.root, "again")
	line := "import --yes --from " + file + " --repository " + again
	ok(t, os.Chmod(contexts, 0o500))
	b.in("a long passphrase\n")
	b.want(line, 1, "permission denied")
	if _, err := os.Stat(again + "/.git"); err != nil {
		t.Fatal(err)
	}
	b.in("a long passphrase\n")
	b.want(line, 1, "error internal", "permission denied") // it made nothing, but the operator named no wrong file
	ok(t, os.Chmod(contexts, 0o700))
	b.in("a long passphrase\n")
	b.want(line, 0, "The context demo is here") // it goes on with that repository
	b.want("context delete --name demo --confirm demo", 0)

	third := filepath.Join(b.root, "third")
	cut.At = func(step string) {
		if step == "repository" {
			write(t, third+"/input-files/environment.yaml", "of somebody else", 0o644)
		}
	}
	for _, code := range []int{1, 2} { // the second one finds the repository, and changes nothing
		b.in("a long passphrase\n")
		b.want("import --yes --from "+file+" --repository "+third, code, "context.repository")
	}
}

// built lets each cluster need a client of its vendor, which the controller does not have, and writes a record of all
// units but one.
func (b *bench) built(but string) {
	b.t.Helper()
	for name, file := range b.Files.(fstest.MapFS) {
		if extension := strings.Split(name, "/"); strings.HasSuffix(name, "/KubernetesCluster/implementation.yaml") {
			head, rest, _ := strings.Cut(string(file.Data), "spec:\n")
			file.Data = []byte(head + "spec:\n  tools:\n    - name: client-of-" + extension[1] +
				"\n      url: https://vendor.example.test/{version}/client-{version}.tar.gz\n      versionFrom: spec.version\n      signature:\n        list: sums.txt.gpg\n" + rest)
		}
	}
	c := b.context()
	model, err := b.session(b.t.Context(), nil).load(os.DirFS(b.repo))
	ok(b.t, err)
	made, err := plan.Make(model, nil, nil)
	ok(b.t, err)
	w, commit := b.begin(c, "apply", map[string]string{})
	defer w.Unlock()
	for _, u := range made.Units {
		if u.ID != but {
			built := store.Source{Commit: commit, Digest: u.Digest}
			ok(b.t, w.Put(store.Record{Unit: u.ID, State: store.Done, Built: built, Known: built}))
		}
	}
}

// The cluster `west` stands on machines of the cluster `hub`. So its build uses the programs of both.
//
// Proves: CONTROLLER-84
func TestAPlanNamesEveryProgramThatItsBuildUses(t *testing.T) {
	b := newBench(t)
	b.built("KubernetesCluster/west")
	result := document(t, b.want("plan --only KubernetesCluster/west -o json", 0))["result"].(map[string]any)
	if got := fmt.Sprint(result["downloads"]); got != "[client-of-demo-kube 1.0 client-of-demo-kube-plus 1.0]" {
		t.Error(got)
	}
}

// A new controller has no client, and after an update of a cluster `capture` writes a version into the input whose client
// nobody ever used. These commands bring it, as `apply` does. Here, that ends at the missing key of the vendor.
//
// Proves: CONTROLLER-84, CONTROLLER-86, OUTPUT-32
func TestALookBringsTheClientOfACluster(t *testing.T) {
	b := newBench(t)
	b.built("")
	for _, line := range []string{"capture --check --name KubernetesCluster/west", "destroy --name KubernetesCluster/west --confirm demo"} {
		_, out, errors := b.run(strings.Fields(line)...)
		if !strings.Contains(out+errors, "/etc/bootwright/keys/demo-kube-plus.asc") {
			t.Errorf("%s goes on without the client:\n%s%s", line, out, errors)
		}
	}

	var said bytes.Buffer
	b.Err = &said
	s := b.session(t.Context(), nil)
	s.typed = &typed{command: &command{name: "capture"}}
	model, err := s.load(os.DirFS(b.repo))
	ok(t, err)
	s.context, err = store.Store{Base: b.Host.Base(), User: b.User}.Open("demo")
	ok(t, err)
	place, err := s.place()
	ok(t, err)
	k, err := s.worker(place, model)
	ok(t, err)
	if k.programs.Show("client 1.0")(); said.String() != "Downloading client 1.0 ...\n" {
		t.Errorf("%q", said.String())
	}
}

// Proves: CONTEXT-17
func TestARebuildSaysWhatItLeftOutAndWhatWasNeverBuilt(t *testing.T) {
	b := newBench(t)
	w, err := b.context().Lock("capture")
	ok(t, err)
	_, err = w.MarkCapture(t.Context(), b.git("rev-parse", "HEAD"), map[string]string{})
	ok(t, err)
	ok(t, w.ChangeKeyring(func(ring keyring.Ring) error {
		for _, name := range []string{"hardware", "of-a-former-input"} {
			ring[keyring.Name(name)] = keyring.Value{Type: "basicAuth", Parts: map[string][]byte{"username": []byte("admin"), "password": []byte("made-up")}, Since: time.Now()}
		}
		return nil
	}))
	w.Unlock()
	file := filepath.Join(b.root, "demo.export")
	b.in("a long passphrase\n")
	b.want("export --to "+file, 0)
	b.want("context delete --name demo --confirm demo", 0)
	rebuild := "import --yes --rebuild --from " + file + " --repository " + b.repo
	b.in("a long passphrase\n")
	b.want(rebuild, 0, "This state was only captured: nothing was ever built from it.",
		"This input does not declare these values, so they are left out: Secret/of-a-former-input.")
	c, err := store.Store{Base: b.Host.Base(), User: b.User}.Open("demo")
	ok(t, err)
	if ring, err := c.Keyring(); err != nil || len(ring) != 1 || ring["Secret/hardware"].Parts == nil {
		t.Error(err, len(ring))
	}
	b.want("context delete --name demo --confirm demo", 0)
	b.in("a long passphrase\n")
	if left := document(t, b.want(rebuild+" -o json", 0))["result"].(map[string]any)["leftOut"]; fmt.Sprint(left) != "[Secret/of-a-former-input]" {
		t.Error(left)
	}
}

// Proves: CONTEXT-19, CONTEXT-20, OUTPUT-26
func TestStatusAndLogs(t *testing.T) {
	b := newBench(t)
	c := b.context()
	b.want("logs", 0, "There is no log yet")
	w, commit := b.begin(c, "apply", map[string]string{"Machine/store-01": "1", "AddonBinding/storage on KubernetesCluster/west": "2", "Machine/store-02": "3"})
	logs := w.Logs("apply")
	log, name, err := logs.New("AddonBinding/storage on KubernetesCluster/west", "create")
	ok(t, err)
	_, err = log.WriteString("first\n\x1b[31mred\x1b[0m\x1b]0;title\x07 end\n")
	ok(t, errors.Join(err, log.Close()))
	_, _, err = logs.New("Machine/store-01", "create")
	ok(t, err)
	logs.Close()
	failed := store.Record{Unit: "AddonBinding/storage on KubernetesCluster/west", State: store.Failed, Log: name,
		Built: store.Source{Commit: commit, Digest: "2"}, Error: &store.Failure{Code: "calls.failed", Message: "it broke\x1b[2J"}}
	ok(t, w.Put(failed))
	ok(t, w.Put(store.Record{Unit: "Machine/store-01", State: store.Done, Built: store.Source{Commit: commit, Digest: "1"}}))
	w.Unlock() // the state of the commit is still from before these records, as while the first `apply` works

	out := b.want("status", 0, "Units: 1 done, 25 not done.", "AddonBinding/storage@west", "it broke (calls.failed)", "Machine/store-02", "it is not built",
		"Next: Run `bootwright logs --name AddonBinding/storage@west`", "note context.export-due")
	if strings.Contains(out, "\x1b") {
		t.Errorf("%q", out)
	}
	b.want("logs", 0, "AddonBinding/storage@west", "Machine/store-01", "create")
	b.want("logs --name storage@west,Machine/store-01", 2, "`logs` takes one unit")
	if out := b.want("logs --name storage@west", 0); !strings.HasSuffix(out, "Z\nfirst\nred end\n") {
		t.Errorf("%q", out)
	}
	b.want("logs --name storage@wst", 2, "cli.unknown", "AddonBinding/storage@west")
	write(t, b.repo+"/README.md", "Of no input file.\n", 0o644)
	b.commit()
	b.want("status", 0, "(incomplete)", "Units: 1 done, 25 not done.")
	write(t, b.repo+"/input-files/environment.yaml", "x", 0o644)
	b.commit()
	b.want("status", 0, "(draft)")
}

// The engine of `west` was done while this cluster was alone in the group. That of `hub` already knows both, and Git owns
// the add-on on the group.
//
// Proves: CONTEXT-19, GROUPS-6, BUILD-21
func TestStatusNamesAnotherGroup(t *testing.T) {
	b := newBench(t)
	write(t, b.repo+"/input-files/pair.yaml", "apiVersion: bootwright.io/v1alpha1\nkind: ClusterGroup\nmetadata:\n  name: pair\n"+
		"spec:\n  clusterRefs: [hub, west]\n  primaryRef: hub\n", 0o644)
	b.commit()
	c := b.context()
	const hub, west = "GitOpsEngine/engine on KubernetesCluster/hub", "GitOpsEngine/engine on KubernetesCluster/west"
	w, commit := b.begin(c, "apply", map[string]string{hub: "1", west: "2"})
	for unit, group := range map[string]string{hub: "hub of hub, west", west: "west of west"} {
		ok(t, w.Put(store.Record{Unit: unit, State: store.Done, Built: store.Source{Commit: commit, Digest: "1"}, Uses: map[string]string{"ClusterGroup/pair": group}}))
	}
	ok(t, w.Put(store.Record{Unit: "AddonBinding/moving on ClusterGroup/pair", State: store.Done, HandedOver: time.Now(), Built: store.Source{Commit: commit, Digest: "3"}}))
	w.Unlock()
	if out := b.want("status", 0, "it gets connected to ClusterGroup/pair again", "Git owns: AddonBinding/moving@pair\n"); strings.Count(out, "again") != 1 {
		t.Error(out)
	}
}

// `destroy` works on a cluster with an add-on, and has failed at a pool. Before that, `apply` has failed at a machine.
// What stands in something that is not done either goes with that, so it has no name of its own in the next command.
//
// Proves: CONTEXT-19, DESTROY-89
func TestStatusNamesTheDestroyThatGoesOn(t *testing.T) {
	b := newBench(t)
	c := b.context()
	w, commit := b.begin(c, "destroy", map[string]string{"Machine/store-01": "1"})
	put := func(unit, state string, destroying bool, needs ...string) {
		t.Helper()
		r := store.Record{Unit: unit, State: state, Destroying: destroying, Needs: needs, Built: store.Source{Commit: commit, Digest: "1"}}
		if state == store.Failed {
			r.Error = &store.Failure{Code: "calls.failed", Message: "it broke"}
		}
		ok(t, w.Put(r))
	}
	const cluster, pool = "KubernetesCluster/west", "StoragePool/volumes"
	put("Machine/store-01", store.Failed, false)
	put("StorageCluster/store", store.Done, false)
	put(pool, store.Failed, true, "StorageCluster/store")
	put(cluster, store.Working, true, "Machine/west-01")
	put("AddonBinding/storage on "+cluster, store.Working, true, cluster, pool)
	says := func(texts ...string) {
		t.Helper()
		out := strings.Join(strings.Fields(b.want("status", 0)), " ")
		for _, text := range texts {
			if !strings.Contains(out, text) {
				t.Errorf("no %q in %s", text, out)
			}
		}
	}
	says(cluster+" removing `bootwright destroy` works now", "Next: Run `bootwright logs`. It shows what works now.")
	w.Unlock()
	says("AddonBinding/storage@west removing `destroy` ended before the result", cluster+" removing `destroy` ended", pool+" removing it broke (calls.failed)",
		"Machine/store-01 failed it broke (calls.failed)", "Next: Run `bootwright logs --name "+pool+"`, remove the cause, then run `bootwright destroy --name "+
			cluster+","+pool+"` to go on with the removal, or `bootwright apply` to build what the input files declare.")
	w, err := c.Lock("destroy")
	ok(t, err)
	ok(t, w.Drop(pool))
	w.Unlock()
	says("Next: Run `bootwright destroy --name " + cluster + "` to go on with the removal, or")
	w, err = c.Lock("apply")
	ok(t, err)
	put(cluster, store.Failed, false, "Machine/west-01") // `apply` has begun with the cluster again, and the add-on still waits
	w.Unlock()
	says(cluster+" failed it broke (calls.failed)", "`bootwright destroy --name "+cluster+"` to go on with the removal, or")
	w, err = c.Lock("destroy")
	ok(t, err)
	ok(t, errors.Join(w.Drop("AddonBinding/storage on "+cluster), w.Drop(cluster)))
	w.Unlock()
	says("Next: Run `bootwright logs --name Machine/store-01`, remove the cause, then run `bootwright apply`.")
}

// Proves: CONTEXT-11, CONTEXT-13, CONTEXT-19
func TestAStateSaysWhatIsMissingWithEqualInput(t *testing.T) {
	b := newBench(t)
	c := b.context()
	commit := b.git("rev-parse", "HEAD")
	s := b.session(t.Context(), nil)
	model, err := s.load(os.DirFS(b.repo))
	ok(t, err)
	units, err := unitNames(model)
	ok(t, err)
	w, err := c.Lock("apply")
	ok(t, err)
	const run, machine = "AddonBinding/storage on KubernetesCluster/west", "Machine/store-01"
	digests := map[string]string{}
	mark := func(state string) {
		t.Helper()
		ok(t, w.Put(store.Record{Unit: machine, State: state, Built: store.Source{Commit: commit, Digest: "1"}, Known: store.Source{Commit: commit, Digest: "1"}}))
		_, err := w.MarkApply(t.Context(), commit, digests)
		ok(t, err)
	}
	for _, unit := range units {
		digests[unit] = "1"
		ok(t, w.Put(store.Record{Unit: unit, State: store.Done, Built: store.Source{Commit: commit, Digest: "1"}, Known: store.Source{Commit: commit, Digest: "1"}}))
	}
	digests[run] = "" // it is done, and not handed over
	mark(store.Working)
	out := b.want("state show --state 1", 0, "State 1: incomplete", "Not built from this commit:", "AddonBinding/storage@west", "not handed over to Git yet", machine, "working")
	if strings.Contains(out, "Every declared unit") || strings.Contains(out, "Machine/store-02") {
		t.Error(out)
	}
	mark(store.Done)
	if out := b.want("state show --state 1", 0, "AddonBinding/storage@west", "not handed over to Git yet"); strings.Contains(out, machine) {
		t.Error(out)
	}
	w.Unlock()
	b.want("status", 0, "(incomplete)", "Units: 26 done, 0 not done.", "Next: Run `bootwright plan`, then `bootwright apply`.")
	w, err = c.Lock("apply")
	ok(t, err)
	digests[run] = "1"
	mark(store.Done)
	w.Unlock()
	b.want("state show --state 1", 0, "State 1: applied", "Every declared unit was built from this commit")
	if out := b.want("status", 0, "(applied)"); strings.Contains(out, "bootwright apply") {
		t.Error(out)
	}
}

// A unit that is complete, and uses something new, is not called done. `plan` says why it gets connected. A group is not new then: it
// has another primary, another member or another workload.
//
// Proves: BUILD-4, BUILD-19, BUILD-21
func TestAPlanSaysWhyACompleteUnitGetsConnected(t *testing.T) {
	unit := func(id string, action plan.Action, news ...string) *plan.Unit {
		return &plan.Unit{ID: id, Object: &input.Object{Kind: &definition.Kind{}}, Action: action, New: news}
	}
	p := planned{open: 2, again: 1, work: &build.Work{Plan: &plan.Plan{Units: []*plan.Unit{
		unit("AddonBinding/a on Machine/m", plan.Complete, "ObjectUser/user"), unit("AddonBinding/b on Machine/m", plan.Connect, "ObjectUser/user"),
		unit("AddonBinding/c on ClusterGroup/hubs", plan.Connect, "ClusterGroup/pair"),
		unit("AddonBinding/d on Machine/m", plan.Connect, "AddonBinding/x on ClusterGroup/pair", "ClusterGroup/pair", "ObjectUser/user")}}}}
	p.units.add("a", "complete", []string{})
	p.units.add("b", "connect", []string{})
	var out strings.Builder
	p.write(&out)
	for _, line := range []string{"1 of 2 units are not done.", "AddonBinding/a@m is complete, and gets connected again, because ObjectUser/user is new.",
		"AddonBinding/b@m stands, and gets connected again, because ObjectUser/user is new.",
		"AddonBinding/c@hubs stands, and gets connected again, because ClusterGroup/pair has changed.",
		"AddonBinding/d@m stands, and gets connected again, because AddonBinding/x@pair, ObjectUser/user are new, and ClusterGroup/pair has changed."} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("no %q in %s", line, out.String())
		}
	}
}

// Proves: BUILD-21
func TestTheReportNamesAMachineWithoutItsCluster(t *testing.T) {
	b := newBench(t)
	var out strings.Builder
	s := &session{context: b.context(), ctx: t.Context(), typed: &typed{command: &command{}}, out: &cleaner{to: &out}, err: &cleaner{to: &out}}
	built := []build.Outcome{{Unit: "Machine/store-01", Done: true}, {Unit: "Machine/store-02", Err: fail.New("build.waits", "it waits")}}
	_ = s.report(&planned{work: &build.Work{Plan: &plan.Plan{}}}, built, map[string]string{"Machine/store-01": "StorageCluster/store", "Machine/store-02": "StorageCluster/store"}, nil)
	const text = "Add each one with the tools of the cluster:\nMACHINE            CLUSTER\nMachine/store-01   StorageCluster/store\n\n"
	if !strings.Contains(out.String(), text) {
		t.Error(out.String())
	}
}

// Proves: CONTEXT-20
func TestALogCanGoBeforeItIsRead(t *testing.T) {
	b := newBench(t)
	s := &session{context: b.context()}
	for _, command := range []string{"apply", "plan"} {
		logs := s.context.Logs(command)
		for _, unit := range []string{"Machine/a", "Machine/b"} {
			log, _, err := logs.New(unit, "read")
			ok(t, errors.Join(err, log.Close()))
		}
		defer logs.Drop()
	}
	all, err := s.context.FindLogs("Machine/a")
	ok(t, err)
	for i, command := range []string{"plan", "apply"} {
		last, text, err := s.lastOf(all, "Machine/a")
		if err != nil || len(last) != 1 || last[0].Command != command || !strings.HasPrefix(text, "# bootwright "+command+" | Machine/a") {
			t.Errorf("%v %v %q", err, last, text)
		}
		ok(t, os.RemoveAll(filepath.Dir(s.context.LogPath(all[1-i].Name))))
	}
	if last, text, err := s.lastOf(all, "Machine/a"); err != nil || len(last) > 0 || text != "" {
		t.Error(err, last, text)
	}
}

func TestExplainAndLists(t *testing.T) {
	b := newBench(t)
	b.want("explain --code build.locked", 0, "BUILD-6", "MUST")
	b.want("explain --code build.lockd", 2, "cli.unknown", "did you mean build.locked?")
	b.want("explain --kind Machine", 0, "spec.hardware.rootDisk.onInstall (string, one of requireBlank overwrite, default: requireBlank)")
	b.want("explain --kind Machin", 2, "did you mean Machine?")
	b.want("extension list", 0, "demo-kube")
	b.want("extension show --name demo-kube", 0, "# ", "spec.config.")
	b.want("extension show --name demo-cube", 2, "did you mean demo-kube?")
	write(t, b.repo+"/addons/own/README.md", "# Own\n", 0o644)
	b.context()
	b.want("addon list", 0, "ingress")
	b.want("addon show --name ingress", 0, "#")
	b.want("addon show --name nothing", 2, "cli.unknown")
	b.want("addon list --context demo", 0, "own", "note addons.invalid")
}

func TestEveryCodeOfTheCommandLineIsExplained(t *testing.T) {
	for _, code := range []string{"cli.usage", "cli.unknown", "cli.no-context", "safety.no-consent", "context.in-use", "input.unknown-reference", "controller.not-ready", "controller.in-use"} {
		if remedy(code) == "" {
			t.Error(code)
		}
	}
	if codes, _ := specs(); len(codes) < 50 {
		t.Error("only", len(codes), "codes")
	}
}

// Each code that a program of the build gives is in a table of a spec. One of an extension begins with its name, or with that
// of the extension that it extends.
//
// Proves: EXTENSIONS-18
func TestEveryCodeOfAnExtensionIsExplained(t *testing.T) {
	set, err := definition.Load(bootwright.Files, nil)
	ok(t, err)
	given, seen := regexp.MustCompile(`(?:(?:Failure|Stop)\(|code=|\.(?:finding|note)\(.*, )"([a-z-]+)(\.[a-z0-9-]+)"`), 0
	ok(t, fs.WalkDir(bootwright.Files, ".", func(name string, _ fs.DirEntry, err error) error {
		parts := strings.Split(name, "/")
		if err != nil || path.Ext(name) != ".py" || slices.Contains(parts, "tests") {
			return err
		}
		mine := map[string]bool{}
		if parts[0] == "extensions" {
			mine[parts[1]] = true
			for _, with := range set.Extensions[parts[1]].Implementations {
				mine[with.Extends] = true
			}
		}
		text, err := fs.ReadFile(bootwright.Files, name)
		for _, code := range given.FindAllStringSubmatch(string(text), -1) {
			seen++
			if remedy(code[1]+code[2]) == "" {
				t.Errorf("%s: no spec explains %s", name, code[1]+code[2])
			}
			if set.Extensions[code[1]] != nil && !mine[code[1]] {
				t.Errorf("%s: %s is a code of another extension", name, code[1]+code[2])
			}
		}
		return err
	}))
	if seen < 200 {
		t.Error("only", seen, "codes")
	}
}

// The specs name `apply` in most remedies. After another command, that advice would be wrong, but not after `plan`: that one
// says what `apply` does. And only a build goes on with other input, or finds a unit complete.
// Proves: OUTPUT-46
func TestTheRemedyNamesTheCommandThatRan(t *testing.T) {
	codes, _ := specs()
	for command, again := range map[string]string{"apply": "apply", "plan": "apply", "destroy --all": "destroy", "capture --check": "capture",
		"machine power --name store-01 --off": "machine power"} {
		typed, err := parse(commands(), strings.Fields(command))
		ok(t, err)
		s := &session{typed: typed}
		found := fail.List{fail.New("build.failed", "The unit is gone.")}
		if s.withNext(found); !strings.HasSuffix(found[0].Next, "and run `"+again+"` again.") || strings.Contains(found[0].Next, "input") {
			t.Errorf("%s: %s", command, found[0].Next)
		}
		for code := range codes {
			found := fail.List{fail.New(code, "x")}
			s.withNext(found)
			if again != "apply" && regexp.MustCompile("(run|repeat|start) `apply`( again|\\.)").MatchString(found[0].Next) {
				t.Errorf("%s after %s: %s", code, command, found[0].Next)
			}
		}
	}
	(&session{typed: &typed{}}).withNext(fail.List{fail.New("internal", "x")}) // no command was found
}

// Proves: CONTROLLER-33, CONTROLLER-34, CONTROLLER-78
func TestControllerCommands(t *testing.T) {
	b := newBench(t)
	b.want("controller check", 3, "NOT READY  Host", "ready      Folders", "what helps")
	b.want("controller install --yes", 2, "controller.unsupported")
	b.context()
	b.want("controller uninstall --yes", 2, "controller.in-use", "only when nobody needs the platform")
	b.want("context delete --name demo --confirm demo", 0)
	b.want("controller uninstall", 2, "This removes", "safety.no-consent")
	b.want("controller uninstall --yes", 0, "Removed: "+b.Host.Base())
	b.want("status", 2, "controller.not-ready", "controller install")
}

// Proves: CLI-52
func TestWhichCommandsBecomeRoot(t *testing.T) {
	b := newBench(t)
	became := ""
	b.Become = func(args []string) error {
		became = strings.Join(args, " ")
		return errors.New("stop")
	}
	for line, want := range map[string]bool{
		"version": false, "explain --code cli.usage": false, "validate --repository " + b.repo: false, "controller check": true,
		"extension list": false, "addon list": false, "status --bad": false, "status --help": false,
		"status": true, "validate": true, "addon list --context x": true, "controller install": true, "context list": true, "import --from a --repository b": true,
	} {
		became = ""
		b.run(strings.Fields(line)...)
		if (became == line) != want {
			t.Errorf("%s: %q", line, became)
		}
	}
}

// Proves: CLI-52, CLI-38, CONTROLLER-41
func TestWhatGoesThroughSudo(t *testing.T) {
	const login = "HTTPS_PROXY=http://user:hidden@proxy.example.test"
	environment := []string{"PATH=/evil", "LD_PRELOAD=x", "BASH_ENV=x", "TERM=xterm", "LC_ALL=C", login, "no_proxy=", "SUDO_UID=7"}
	if left := strings.Join(kept(environment, "SUDO_UID"), " "); left != "TERM=xterm LC_ALL=C SUDO_UID=7" {
		t.Error(left)
	}
	file, err := giveProxy(environment)
	ok(t, err)
	defer os.Remove(file)
	args := []string{"status", "--context", "a b"}
	if line := strings.Join(sudoLine(file, "/usr/bin/bootwright", args), "|"); line != "/usr/bin/sudo|--preserve-env=BOOTWRIGHT_PROXY|--|/usr/bin/bootwright|status|--context|a b" {
		t.Error(line)
	}
	if line := strings.Join(sudoLine("", "/usr/bin/bootwright", args), "|"); line != "/usr/bin/sudo|--|/usr/bin/bootwright|status|--context|a b" {
		t.Error(line)
	}
	if info, err := os.Lstat(file); err != nil || info.Mode() != 0o600 {
		t.Fatal(info, err)
	}
	if got, err := takeProxy(file, os.Getuid()); err != nil || !slices.Equal(got, []string{login}) {
		t.Error(got, err)
	}
	if got, err := takeProxy(file, os.Getuid()); got != nil || fail.Code(err) != "controller.not-ready" {
		t.Error("it was read twice:", got, err)
	}
	const most = 1 << 16
	long := func(n int) []string { return []string{"NO_PROXY=" + strings.Repeat("x", n-len("NO_PROXY="))} }
	file, err = giveProxy(long(most))
	ok(t, err)
	if got, err := takeProxy(file, os.Getuid()); err != nil || !slices.Equal(got, long(most)) {
		t.Error("the longest one:", len(got), err)
	}
	if file, err := giveProxy(long(most + 1)); file != "" || !strings.Contains(fmt.Sprint(err), "65537 bytes") {
		t.Error("a part of it would get lost:", file, err)
	}
	if file, err := giveProxy([]string{"TERM=xterm", "HTTPS_PROXY="}); file != "" || err != nil {
		t.Error("a file for nothing:", file, err)
	}
}

// In a mount namespace of the test, this program stands in for `sudo`.
//
// Proves: CONTROLLER-81
func TestSudoReplacesTheProcess(t *testing.T) {
	if _, err := os.Stat(sudo); err != nil {
		t.Skip("this host has no sudo")
	}
	if os.Getenv("APART") == "" {
		cmd := exec.Command("unshare", "--map-root-user", "--mount", os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
		cmd.Env = append(os.Environ(), "APART=yes")
		self, err := os.Executable()
		ok(t, err)
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), fmt.Sprintf("%d /usr/bin/sudo -- %s status", cmd.Process.Pid, self)) {
			t.Errorf("%v: %s", err, out)
		}
		return
	}
	os.Args[0] = "bootwright" // as the shell gives it
	file := t.TempDir() + "/sudo"
	write(t, file, "#!/bin/sh\necho $$ $0 $*\n", 0o755)
	ok(t, unix.Mount(file, sudo, "", unix.MS_BIND, ""))
	os.Clearenv()
	t.Fatal(becomeRoot([]string{"status"}))
}

// Proves: CONTROLLER-41
func TestRootTakesTheProxyOnlyFromAPrivateFileOfTheCaller(t *testing.T) {
	const good = "https_proxy=http://proxy.example.test"
	me, other := os.Getuid(), os.Getuid()+1
	for name, c := range map[string]struct {
		account int
		change  func(file string) (path string, err error)
		want    []string
	}{
		"as it is":           {me, func(file string) (string, error) { return file, nil }, []string{good}},
		"of another account": {other, func(file string) (string, error) { return file, nil }, nil},
		"open to others":     {me, func(file string) (string, error) { return file, os.Chmod(file, 0o640) }, nil},
		"a link": {me, func(file string) (string, error) {
			return file + "0", os.Symlink(file, file+"0")
		}, nil},
		"a pipe": {me, func(file string) (string, error) {
			return file, errors.Join(os.Remove(file), unix.Mkfifo(file, 0o600))
		}, nil},
		"in another folder": {me, func(file string) (string, error) {
			path := t.TempDir() + "/bootwright-proxy-1"
			return path, os.WriteFile(path, []byte(good), 0o600)
		}, nil},
		"by a detour": {me, func(file string) (string, error) { return "/dev/shm/../shm/" + filepath.Base(file), nil }, nil},
	} {
		file, err := giveProxy([]string{good})
		ok(t, err)
		defer os.Remove(file)
		path, err := c.change(file)
		ok(t, err)
		defer os.Remove(path)
		if got, err := takeProxy(path, c.account); !slices.Equal(got, c.want) || (err == nil) != (c.want != nil) {
			t.Errorf("%s: %v %v", name, got, err)
		}
		if _, err := os.Lstat(path); (err != nil) != (c.want != nil) {
			t.Errorf("%s: only what is taken goes away: %v", name, err)
		}
	}

	file, err := giveProxy([]string{good})
	ok(t, err)
	defer os.Remove(file)
	ok(t, os.WriteFile(file, []byte("PATH=/evil\x00"+good+"\x00LD_PRELOAD=x"), 0o600))
	ok(t, os.Chtimes(file, time.Time{}, time.Now().Add(-2*time.Hour)))
	if got, err := takeProxy(file, me); err != nil || !slices.Equal(got, []string{good}) {
		t.Error("root takes more than a proxy:", got, err)
	}
	file, err = giveProxy([]string{good}) // and then it grows
	ok(t, err)
	ok(t, os.WriteFile(file, []byte(good+"\x00NO_PROXY="+strings.Repeat("x", 1<<16)), 0o600))
	if got, err := takeProxy(file, me); got != nil || err == nil {
		t.Error("root takes a part:", len(got), err)
	}
	file, err = giveProxy([]string{good}) // and then sudo refuses
	ok(t, err)
	ok(t, os.Chtimes(file, time.Time{}, time.Now().Add(-2*time.Hour)))
	next, err := giveProxy([]string{good})
	ok(t, err)
	defer os.Remove(next)
	if _, err := os.Lstat(file); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a file that nobody took stays:", err)
	}
}

// Proves: OUTPUT-26
func TestClean(t *testing.T) {
	for text, want := range map[string]string{
		"plain\ttext\n": "plain\ttext\n", "\x1b[1;31mred\x1b[0m": "red", "a\x1b]8;;http://x\x07link\x1b]8;;\x1b\\": "alink",
		"50%\r100%\r\n": "50%\n100%\n", "bell\a\b": "bell", "c1\u009b31m": "c131m", "\u202eevil": "evil", "\xff": "\ufffd", "é 日本": "é 日本", "\x1b": "",
	} {
		if got := clean(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// Proves: OUTPUT-26, SAFETY-86
func TestNoTextMakesALineOfItsOwn(t *testing.T) {
	const evil = "broken\r\nFORGED\rFORGED\nFORGED"
	var out bytes.Buffer
	to := &cleaner{to: &out}
	writeProblems(to, "error", fail.List{{Code: "demo.failed", Object: "Machine/" + evil, Path: evil, File: evil, Line: 1, Message: evil, Detail: []string{evil}, Next: evil}})
	writeLoss(to, []string{"disk " + evil, "disk b"})
	for text := range strings.Lines(out.String()) {
		if strings.HasPrefix(text, "FORGED") {
			t.Errorf("%q", out.String())
		}
	}
	if !strings.HasSuffix(out.String(), "\n  disk broken FORGED FORGED FORGED\n  disk b\n") {
		t.Errorf("not one line for each loss: %q", out.String())
	}
}

// Proves: CONTEXT-6, CONTEXT-8
func TestADamagedContextCanBeGivenUp(t *testing.T) {
	b := newBench(t)
	w, commit := b.begin(b.context(), "apply", map[string]string{"Machine/store-01": "x"})
	ok(t, w.Put(store.Record{Unit: "Machine/store-01", State: store.Working, Built: store.Source{Commit: commit, Digest: "x"}}))
	w.Unlock()
	records, err := filepath.Glob(b.Host.Base() + "/contexts/demo/records/*")
	ok(t, err)
	write(t, records[0], "{", 0o600)
	b.want("status", 2, "context.damaged", records[0], "Next: ")
	b.want("context delete --name demo --confirm demo", 2, "context.damaged")
	write(t, b.Host.Base()+"/contexts/demo/context.json", "{", 0o600)
	b.want("context list", 0, "demo")
	b.want("context delete --name demo --abandon --confirm demo", 0, "whatever its damaged records name")
	b.want("context list", 0, "There is no context")
}

// An import loses what came after the export. So a smaller problem has its own remedy, and that one works.
//
// Proves: CONTEXT-8, OUTPUT-46
func TestASmallProblemOfAContextHasASmallRemedy(t *testing.T) {
	b := newBench(t)
	folder := filepath.Clean(b.context().LogPath(".."))
	b.want("secret generate --yes", 0)
	about, err := os.ReadFile(folder + "/context.json")
	ok(t, err)
	const list, generate = "secret list", "secret generate --yes"
	for _, c := range []struct {
		name, line, next string
		spoil            func() error
		repair           func(advised string) error
	}{
		{"another account had access", "status", "When it was only a mistake", func() error {
			return exec.Command("chmod", "-R", "755", folder).Run()
		}, func(advised string) error {
			return exec.Command("sh", "-c", regexp.MustCompile("`(chmod [^`]*)`").FindStringSubmatch(advised)[1]).Run()
		}},
		{"a newer build wrote it", list, "use the build of Bootwright that wrote it", func() error {
			return os.WriteFile(folder+"/context.json", bytes.Replace(about, []byte(`"format": 2`), []byte(`"format": 3`), 1), 0o600)
		}, func(string) error { return os.WriteFile(folder+"/context.json", about, 0o600) }},
		{"it cannot be read now", list, "Remove the cause that the message names", func() error {
			return errors.Join(os.Rename(folder+"/key", folder+"/kept"), os.Symlink("kept", folder+"/key"))
		}, func(string) error { return os.Rename(folder+"/kept", folder+"/key") }},
		{"somebody deleted the lock", generate, "make the file again", func() error { return os.Remove(folder + "/lock") }, func(advised string) error {
			return exec.Command("sh", "-c", regexp.MustCompile("`(install [^`]*)`").FindStringSubmatch(advised)[1]).Run()
		}},
	} {
		ok(t, c.spoil())
		_, _, advised := b.run(strings.Fields(c.line)...)
		if !strings.Contains(advised, c.next) || strings.Contains(advised, "`context delete --abandon`") {
			t.Fatalf("%s:\n%s", c.name, advised)
		}
		ok(t, c.repair(advised))
		b.want(c.line, 0)
	}
	write(t, folder+"/keyring", "{", 0o600) // now something is lost
	b.want(list, 2, "secrets.keyring-unreadable", "Copy the folder of the context to a safe place first")
}

// Proves: DESTROY-81, DESTROY-86, DESTROY-90
func TestForget(t *testing.T) {
	b := newBench(t)
	c := b.context()
	const one, two, cluster, pool, storage = "Machine/store-01", "Machine/store-02", "StorageCluster/store", "StoragePool/volumes",
		"AddonBinding/storage on KubernetesCluster/west"
	w, commit := b.begin(c, "apply", map[string]string{one: "1"})
	built := func() {
		t.Helper()
		for unit, needs := range map[string][]string{one: nil, two: nil, cluster: {one, two}, pool: {cluster}, storage: {"KubernetesCluster/west", pool}} {
			ok(t, w.Put(store.Record{Unit: unit, State: store.Done, Needs: needs, Built: store.Source{Commit: commit, Digest: "1"}}))
		}
	}
	built()
	given := map[string][]byte{"username": []byte("user"), "password": []byte("given-by-the-product")}
	ok(t, w.ChangeKeyring(func(ring keyring.Ring) error {
		return ring.Give(cluster+"/admin", keyring.Spec{Type: "usernamePassword"}, cluster, given, time.Time{})
	}))
	records, err := w.Records()
	ok(t, err)
	r := records[cluster]
	r.Secrets = []string{cluster + "/admin"}
	ok(t, w.Put(r))
	w.Unlock()
	left := func(want ...string) {
		t.Helper()
		records, err := c.Records()
		if got := slices.Sorted(maps.Keys(records)); err != nil || !slices.Equal(got, want) {
			t.Error(got, err)
		}
	}
	for _, command := range []string{"forget", "destroy"} { // a similar name can be the machine next to the right one
		_, out, errors := b.run(command, "--name", "Machine/store-03", "--confirm", "demo")
		if said := out + errors; !strings.Contains(said, `this context has no record of "Machine/store-03"`) || strings.Contains(said, "store-01") {
			t.Errorf("%s: %s", command, said)
		}
	}
	b.want("forget --name Machine/store-01,,x --confirm demo", 2, "cli.unknown", `no record of ""`, `no record of "x"`)
	b.want("forget --name Machine/store-01 --all", 2, "cli.usage")
	b.want("destroy --name Machine/store-01 --confirm demo", 2, "destroy.member", "it is a member of StorageCluster/store, which stays",
		"then run `bootwright forget --name Machine/store-01`. Or name the cluster too")
	both := "forget --name " + one + "," + two
	b.want(both, 2, "This gets lost", "the secret value StorageCluster/store/admin", "safety.no-consent")
	_, _, says := b.run(strings.Fields(both)...)
	says = strings.Join(strings.Fields(says), " ")
	for _, text := range []string{one + " you named it", cluster + " it stands in Machine/store-01, Machine/store-02", pool + " it stands in " + cluster,
		"These units need one of them, and stay.", "AddonBinding/storage@west " + pool} {
		if !strings.Contains(says, text) {
			t.Errorf("no %q in %s", text, says)
		}
	}
	left(storage, one, two, cluster, pool)
	b.want(both+" --confirm demo", 0, "Forgotten: ", "bootwright capture", "bootwright apply")
	left(storage)
	if ring, err := c.Keyring(); err != nil || len(ring) > 0 {
		t.Error("a value of a forgotten unit stays:", len(ring), err)
	}
	// What stays has a need without a record now.
	b.want("status", 0, "Units: 1 done", "Next: Run `bootwright plan`, then `bootwright apply`.")

	w, err = c.Lock("apply")
	ok(t, err)
	built()
	ok(t, w.Put(store.Record{Unit: pool, State: store.Done, Needs: []string{cluster}, Built: store.Source{Commit: strings.Repeat("0", 40), Digest: "1"}}))
	w.Unlock()
	const unknown = "Bootwright cannot read the input from which these units were built, so it does not know whether they stand in one of them: " + pool + "."
	b.want("forget --name "+cluster+" --confirm demo", 0, unknown)
	left(storage, one, two, pool)
	// A former try was cut after this one of three. The same line does not hide a typing error, and names the way on.
	const three = " --name storage@west," + cluster + "," + pool + " --confirm demo"
	for _, command := range []string{"forget", "destroy"} {
		b.want(command+three, 2, `cli.unknown: this context has no record of "`+cluster+`"`, "Run `bootwright status`.",
			"When an earlier try took it away, go on with `bootwright "+command+" --name AddonBinding/storage@west,"+pool+"`.")
	}
	left(storage, one, two, pool)
	b.want("forget --all", 2, "This gets lost", "the record of AddonBinding/storage@west", "safety.no-consent")
	b.want("forget --all --confirm demo", 0, "Forgotten: ")
	left()
	b.want("forget --all --confirm demo", 0, "This context has no records.")
}

// A cluster of a group is lost. What Git owns of the group can be on the other one with its data. So its record stays, and
// `forget` names it, unless it goes too. The question says when a second one could run, and what still places the group.
//
// Proves: GROUPS-10, GROUPS-14, DESTROY-86
func TestForgetAMemberOfAGroup(t *testing.T) {
	b := newBench(t)
	const hub, west, volumes, forge, says = "KubernetesCluster/hub", "KubernetesCluster/west", "AddonBinding/storage on KubernetesCluster/west", "AddonBinding/forge on ClusterGroup/pair", "Git owns AddonBinding/forge@pair"
	const off, second = "Switch off a cluster that can still run", "When AddonBinding/forge@pair still runs"
	const again = "AddonBinding/elsewhere@other has made can still start AddonBinding/forge@pair on any member, with its data"
	const moves, places = "AddonBinding/elsewhere@other", "still places ClusterGroup/pair, and nobody here would know it any more. While its cluster answers, run `bootwright destroy --name AddonBinding/elsewhere@other`"
	file := b.repo + "/input-files/addons/forge.yaml"
	text, err := os.ReadFile(file)
	ok(t, err)
	const cluster = "kind: KubernetesCluster\n\n    names:\n      - hub\n"
	if !strings.Contains(string(text), cluster) {
		t.Fatalf("%s", text)
	}
	write(t, file, strings.Replace(string(text), cluster, "kind: ClusterGroup\n\n    names:\n      - pair\n\n  gitOps:\n    repositoryRef: base\n", 1), 0o644)
	write(t, b.repo+"/input-files/groups/pair.yaml", "apiVersion: bootwright.io/v1alpha1\nkind: ClusterGroup\nmetadata:\n  name: pair\n\nspec:\n  clusterRefs:\n    - hub\n    - west\n\n  primaryRef: hub\n", 0o644)
	b.commit()
	c := b.context()
	w, commit := b.begin(c, "apply", map[string]string{hub: "1"})
	for _, r := range []store.Record{{Unit: hub}, {Unit: west}, {Unit: volumes}, {Unit: forge, Needs: []string{hub, west, volumes}, HandedOver: time.Now()},
		{Unit: "AddonBinding/elsewhere on KubernetesCluster/other", Places: "ClusterGroup/pair"}} {
		r.State, r.Built = store.Done, store.Source{Commit: commit, Digest: "1"}
		ok(t, w.Put(r))
	}
	w.Unlock()
	for _, c := range []struct {
		name        string
		says, hides []string
	}{
		{hub, []string{says, off}, []string{second, places, again}},
		{"AddonBinding/storage@west", []string{says}, []string{off, second}}, // no member goes
		{moves, []string{places}, []string{says, off, second, again}},
		{west + ",AddonBinding/forge@pair", []string{second, again}, []string{says, off, places}},
	} {
		b.want("forget --name "+c.name, 2, append(c.says, "safety.no-consent")...)
		_, _, said := b.run("forget", "--name", c.name)
		for _, text := range c.hides {
			if strings.Contains(said, text) {
				t.Errorf("for %s, it also says %q:\n%s", c.name, text, said)
			}
		}
	}
	b.want("forget --confirm demo --name "+hub, 0, says)
	records, err := c.Records()
	if ok(t, err); records[hub].Unit != "" || records[forge].HandedOver.IsZero() {
		t.Errorf("the records are %+v", records)
	}
	b.want("forget --confirm demo --name "+west+",AddonBinding/forge@pair", 0, "Forgotten: AddonBinding/forge@pair", second)
}

// Proves: CLI-38, NETWORKS-42, NETWORKS-44
func TestTheProxyOfTheController(t *testing.T) {
	b := newBench(t)
	s := b.session(t.Context(), nil)
	proxy := func(ring keyring.Ring) (call.Proxy, error) {
		model, err := s.load(os.DirFS(b.repo))
		ok(t, err)
		found, authority, err := egress(model, ring)
		if err == nil && found.HTTPS != "" && string(authority) != "authority" {
			t.Errorf("authority %q", authority)
		}
		return found, err
	}
	if found, err := proxy(nil); err != nil || found != (call.Proxy{}) {
		t.Error("without a profile:", found, err)
	}
	for i, object := range strings.Split(withProxy, "---\n") {
		write(t, fmt.Sprintf("%s/input-files/way-%d.yaml", b.repo, i), object, 0o644)
	}
	ok(t, os.Remove(b.repo+"/input-files/machines/controller.yaml"))
	if _, err := proxy(nil); fail.Code(err) != "secrets.value-missing" || len(fail.All(err)) != 2 {
		t.Error("without its values:", err)
	}
	ring := keyring.Ring{"Secret/way-login": {Parts: map[string][]byte{"username": []byte("ops"), "password": []byte("p@ss")}},
		"Secret/way-authority": {Parts: map[string][]byte{"ca.crt": []byte("authority")}}}
	found, err := proxy(ring)
	if err != nil || found.HTTPS != "http://ops:p%40ss@way.example.test:3128" || found.HTTP != "" {
		t.Error(found, err)
	}
	hosts := strings.Split(found.Exceptions, ",")
	for _, host := range []string{".outside.example.test", "192.0.2.10", "192.0.2.201", "store-01.example.test", ".west.clusters.example.test"} {
		if !slices.Contains(hosts, host) {
			t.Errorf("no %s in %s", host, found.Exceptions)
		}
	}
}

const withProxy = `apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: controller

spec:
  os:
    provided: {}

  access:
    local: {}

  egressProfileRef: way

  network:
    contacts:
      - name: main
        address: 192.0.2.10
---
apiVersion: bootwright.io/v1alpha1
kind: EgressProfile
metadata:
  name: way

spec:
  proxyRef: way

  noProxy:
    - .outside.example.test
---
apiVersion: bootwright.io/v1alpha1
kind: Proxy
metadata:
  name: way

spec:
  httpsProxy: http://way.example.test:3128
  credentialsRef: way-login
  trustBundleRef: way-authority
---
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: way-login

spec:
  type: usernamePassword
---
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: way-authority

spec:
  type: caBundle
`
