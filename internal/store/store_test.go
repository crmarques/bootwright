package store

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
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/git"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

func must[T any](t testing.TB) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func ok(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantCode(t *testing.T, err error, code, text string) *fail.Error {
	t.Helper()
	if fail.Code(err) != code || !strings.Contains(err.Error(), text) {
		t.Fatalf("got %v, want %s with %q", err, code, text)
	}
	return fail.All(err)[0]
}

// plain runs Git as an operator would.
func plain(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("/usr/bin/git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=Op", "GIT_AUTHOR_EMAIL=op@example.com", "GIT_COMMITTER_NAME=Op", "GIT_COMMITTER_EMAIL=op@example.com"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitFile(t testing.TB, dir, name, text string) string {
	t.Helper()
	ok(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755))
	ok(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644))
	plain(t, dir, "add", "-A")
	plain(t, dir, "commit", "-qm", name)
	return plain(t, dir, "rev-parse", "HEAD")
}

// fixture has a context `lab` and an input repository with one commit, below one folder that a test can copy.
func fixture(t testing.TB) (s Store, c *Context, repository, commit string) {
	t.Helper()
	root := must[string](t)(filepath.EvalSymlinks(t.TempDir()))
	repository = filepath.Join(root, "input")
	ok(t, os.Mkdir(repository, 0o755))
	plain(t, repository, "init", "-q", "-b", "main")
	commit = commitFile(t, repository, "input-files/env.yaml", "a: 1\n")
	s = Store{Base: filepath.Join(root, "base"), User: os.Getuid(), Build: "test (abc)"}
	return s, must[*Context](t)(s.Init(t.Context(), "lab", repository)), repository, commit
}

func lock(t testing.TB, c *Context) *Writer {
	t.Helper()
	w := must[*Writer](t)(c.Lock("apply"))
	t.Cleanup(w.Unlock)
	return w
}

func done(unit, commit, digest string) Record {
	return Record{Unit: unit, State: Done, Built: Source{commit, digest}, Owner: "mark"}
}

// Proves: CONTEXT-1, CONTEXT-2
func TestInit(t *testing.T) {
	s, c, repository, _ := fixture(t)
	if len(c.ID) != 32 || c.Repository != repository {
		t.Fatal(c)
	}
	if records := must[map[string]Record](t)(c.Records()); len(records) != 0 {
		t.Fatal(records)
	}
	if ring := must[keyring.Ring](t)(c.Keyring()); len(ring) != 0 {
		t.Fatal(ring)
	}
	if states := must[[]State](t)(c.States(t.Context())); len(states) != 0 {
		t.Fatal(states)
	}
	_, err := s.Init(t.Context(), "lab", repository)
	wantCode(t, err, "context.exists", "lab")
	_, err = s.Init(t.Context(), "other", t.TempDir())
	wantCode(t, err, "context.repository", "not a git repository")
	for _, name := range []string{"", "Lab", "a/b", "..", "-a", strings.Repeat("a", 41)} {
		_, err = s.Init(t.Context(), name, repository)
		wantCode(t, err, "cli.usage", "cannot be the name")
	}
	second := must[*Context](t)(s.Init(t.Context(), "second", repository))
	if second.ID == c.ID {
		t.Fatal("two contexts have one id")
	}
	err = filepath.WalkDir(s.Base, func(path string, d fs.DirEntry, err error) error {
		if err != nil || strings.Contains(path, "commits.git/") {
			return err
		}
		if info := must[fs.FileInfo](t)(d.Info()); path != s.Base && info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s has the mode %v", path, info.Mode())
		}
		return nil
	})
	ok(t, err)
}

func TestChooseAndList(t *testing.T) {
	s, c, repository, _ := fixture(t)
	_, err := s.Open("")
	wantCode(t, err, "cli.no-context", "chosen")
	_, err = s.Open("none")
	if e := wantCode(t, err, "cli.unknown", "none"); !slices.Equal(e.Detail, []string{"lab"}) {
		t.Fatal(e.Detail)
	}
	must[*Context](t)(s.Init(t.Context(), "zoo", repository))
	ok(t, s.Use("lab"))
	if got := must[*Context](t)(s.Open("")); got.ID != c.ID {
		t.Fatal(got)
	}
	other := s
	other.User++
	_, err = other.Open("")
	wantCode(t, err, "cli.no-context", "chosen")
	if others := must[[]*Context](t)(c.Others()); len(others) != 1 || others[0].Name != "zoo" {
		t.Fatal(others)
	}
	ok(t, os.Chmod(filepath.Join(s.folder("zoo"), "context.json"), 0o644))
	_, err = c.Others()
	wantCode(t, err, "context.damaged", "zoo")
	list := must[[]Entry](t)(s.List())
	if len(list) != 2 || !list[0].Current || list[0].Err != nil || list[1].Current || fail.Code(list[1].Err) != "context.damaged" || list[1].Context.Name != "zoo" {
		t.Fatal(list)
	}
	ok(t, s.remove(t.Context(), "lab", false))
	_, err = s.Open("")
	wantCode(t, err, "cli.no-context", "deleted")
	must[*Context](t)(s.Init(t.Context(), "lab", repository))
	_, err = s.Open("")
	wantCode(t, err, "cli.no-context", "another one")
}

// Proves: CONTEXT-8
func TestListWhileAnotherContextIsDeleted(t *testing.T) {
	s, _, repository, _ := fixture(t)
	mine := must[*Context](t)(s.Init(t.Context(), "mine", repository))
	ended := make(chan error, 1)
	go func() {
		var err error
		for stop := time.Now().Add(2 * time.Second); err == nil && time.Now().Before(stop); {
			if err = s.remove(t.Context(), "lab", false); err == nil {
				_, err = s.Init(t.Context(), "lab", repository)
			}
		}
		ended <- err
	}()
	for {
		select {
		case err := <-ended:
			ok(t, err)
			return
		default:
			must[[]*Context](t)(mine.Others())
		}
	}
}

// remove is all of `context delete`: the look, and the deletion of what it has shown.
func (s Store) remove(ctx context.Context, name string, abandon bool) error {
	id := ""
	var units []string
	if c, err := s.Open(name); err == nil {
		records, _ := c.Records()
		id, units = c.ID, slices.Sorted(maps.Keys(records))
	}
	return s.Delete(ctx, name, id, units, abandon)
}

// Proves: SAFETY-88
func TestDeleteRemovesOnlyWhatWasShown(t *testing.T) {
	s, c, repository, commit := fixture(t)
	release := must[func()](t)(s.Exclusive(t.Context())) // an `import` works
	ended := make(chan error, 1)
	go func() { ended <- s.Delete(t.Context(), "lab", c.ID, nil, true) }()
	w := lock(t, c)
	ok(t, w.Put(done("Machine/a", commit, "1")))
	w.Unlock()
	release()
	wantCode(t, <-ended, "safety.no-consent", "another command changed the context lab")
	ok(t, s.Delete(t.Context(), "lab", c.ID, []string{"Machine/a"}, true))

	again := must[*Context](t)(s.Init(t.Context(), "lab", repository))
	for _, abandon := range []bool{false, true} {
		wantCode(t, s.Delete(t.Context(), "lab", c.ID, nil, abandon), "safety.no-consent", "another command changed the context lab")
	}
	ok(t, s.Delete(t.Context(), "lab", again.ID, nil, false))
}

// Proves: CONTEXT-5
func TestDeleteWhileACommandWorksWithoutItsLockFile(t *testing.T) {
	for how, change := range map[string]func(path string) error{
		"removed": os.Remove,
		"replaced": func(path string) error { // a backup came back
			return errors.Join(os.WriteFile(path+".new", nil, 0o600), os.Rename(path+".new", path))
		},
	} {
		t.Run(how, func(t *testing.T) {
			s, c, _, _ := fixture(t)
			w := lock(t, c)
			ok(t, change(c.path("lock")))
			wantCode(t, s.remove(t.Context(), "lab", true), "context.busy", fmt.Sprintf("the process %d works", os.Getpid()))
			w.Unlock()
			ok(t, s.remove(t.Context(), "lab", true))
		})
	}
}

// Proves: CONTEXT-6
func TestDelete(t *testing.T) {
	s, c, repository, commit := fixture(t)
	w := lock(t, c)
	ok(t, w.Put(done("Machine/a", commit, "1")))
	wantCode(t, s.remove(t.Context(), "lab", true), "context.busy", "`bootwright apply`")
	w.Unlock()
	if e := wantCode(t, s.remove(t.Context(), "lab", false), "context.in-use", "1 units"); !slices.Equal(e.Detail, []string{"Machine/a"}) {
		t.Fatal(e.Detail)
	}
	// A damaged context is no reason to delete it, unless it is given up.
	ok(t, os.WriteFile(c.path("context.json"), []byte("{"), 0o600))
	wantCode(t, s.remove(t.Context(), "lab", false), "context.damaged", "context.json")
	ok(t, os.Remove(c.path("lock")))
	ok(t, s.remove(t.Context(), "lab", true))
	if entries := must[[]os.DirEntry](t)(os.ReadDir(s.contexts())); len(entries) != 0 {
		t.Fatal(entries)
	}
	wantCode(t, s.remove(t.Context(), "lab", true), "cli.unknown", "lab")
	if _, err := os.Stat(repository); err != nil {
		t.Fatal("the input repository is not part of a context")
	}
}

// The program before the first version kept its contexts in the same folder. A platform can still live from one.
//
// Proves: CONTEXT-10
func TestTheContextOfAnOlderProgram(t *testing.T) {
	s, _, _, _ := fixture(t)
	ok(t, os.Mkdir(s.folder("old"), 0o700))
	ok(t, os.WriteFile(s.folder("old")+"/id", []byte("ctx-0123456789abcdef0123456789abcdef"), 0o600))
	_, err := s.Open("old")
	if e := wantCode(t, err, "context.damaged", "format 0"); !strings.Contains(e.Next, "the build of Bootwright that wrote it") {
		t.Error(e.Next)
	}
}

// Proves: CONTEXT-7, CONTEXT-10
func TestRecordsComeBackAsTheyWere(t *testing.T) {
	_, c, _, commit := fixture(t)
	w := lock(t, c)
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	long := "AddonBinding/" + strings.Repeat("a", 253) + " on KubernetesCluster/" + strings.Repeat("b", 253)
	full := Record{
		Unit: "AddonBinding/storage on KubernetesCluster/west", State: Failed, Built: Source{commit, "d1"}, Known: Source{commit, "d2"},
		Owner: "mark", Needs: []string{"KubernetesCluster/west"}, Steps: []string{"operator"},
		Facts:   map[string]any{"url": "https://x.example.com/?a&b<c>", "big": json.Number("12345678901234567890"), "list": []any{"é", nil, true}},
		Outputs: map[string]any{"one": map[string]any{"b": "2", "a": "1"}},
		Objects: []Object{{Step: "operator", APIVersion: "v1", Kind: "Namespace", Name: "x", UID: "u"}, {Step: "operator", APIVersion: "apps/v1", Kind: "Deployment", Namespace: "x", Name: "y", Existing: true}},
		Error:   &Failure{"addons.refused", "no\nway", []string{"line"}}, HandedOver: when, Started: when, Ended: when.Add(time.Minute), Log: "x/0001.log",
	}
	records := []Record{full, done(long, commit, "1"), done(long+"c", commit, "2"), done("AddonBinding/a_b", commit, "3"), done("AddonBinding/a/b", commit, "4")}
	for _, r := range records {
		ok(t, w.Put(r))
	}
	got := must[map[string]Record](t)(c.Records())
	if len(got) != len(records) {
		t.Fatal(slices.Collect(maps.Keys(got)))
	}
	for _, want := range records {
		want.Format = format
		if want.Known == (Source{}) {
			want.Known = want.Built
		}
		a, b := must[[]byte](t)(encode(want)), must[[]byte](t)(encode(got[want.Unit]))
		if !bytes.Equal(a, b) {
			t.Fatalf("%s\n%s", a, b)
		}
	}
	ok(t, w.Drop(full.Unit))
	ok(t, w.Drop(full.Unit))
	if _, exists := must[map[string]Record](t)(c.Records())[full.Unit]; exists {
		t.Fatal("the record is still there")
	}
	for name, r := range map[string]Record{
		"unit":    done("../x", commit, "1"),
		"state":   {Unit: "Machine/a", State: "ready", Built: Source{commit, "1"}},
		"error":   {Unit: "Machine/a", State: Failed, Built: Source{commit, "1"}},
		"end":     {Unit: "Machine/a", State: Done, Built: Source{commit, "1"}, Removing: true},
		"destroy": {Unit: "Machine/a", State: Done, Built: Source{commit, "1"}, Destroying: true},
		"digest":  done("Machine/a", commit, ""),
		"commit":  done("Machine/a", "main", "1"),
		"secrets": {Unit: "Machine/a", State: Done, Built: Source{commit, "1"}, Secrets: []string{"Secret/missing"}},
	} {
		if err := w.Put(r); err == nil {
			t.Errorf("a record with a wrong %s was stored", name)
		}
	}
}

// Proves: CONTEXT-8, CONTEXT-10
func TestDamagedRecordsAreNeverMissing(t *testing.T) {
	_, c, _, commit := fixture(t)
	w := lock(t, c)
	r := done("Machine/a", commit, "1")
	r.Facts = map[string]any{"address": "192.0.2.1"}
	ok(t, w.Put(r))
	ok(t, w.Put(done("Machine/b", commit, "1")))
	path := c.path("records/" + slug("Machine/a") + ".json")
	good := must[[]byte](t)(os.ReadFile(path))
	change := func(old, new string) func() error {
		return func() error { return os.WriteFile(path, bytes.Replace(good, []byte(old), []byte(new), 1), 0o600) }
	}
	for name, damage := range map[string]func() error{
		"empty":          func() error { return os.Truncate(path, 0) },
		"cut":            func() error { return os.Truncate(path, int64(len(good)-2)) },
		"readable":       func() error { return os.Chmod(path, 0o640) },
		"a link":         func() error { return os.Rename(path, path+".x") },
		"two names":      func() error { return os.Link(path, c.path("second")) },
		"other format":   change(`"format": 2`, `"format": 3`),
		"format 0":       change(`"format": 2`, `"format": 0`),
		"format 1":       change(`"format": 2`, `"format": 1`), // without Made and Uses, nothing would be connected again
		"unknown member": change(`"state"`, `"more": 1, "state"`),
		"double member":  change(`"state"`, `"state": "done", "state"`),
		"other letters":  change(`"state"`, `"State"`),
		"more after it":  change("}\n}\n", "}\n}\n{}"),
		"other unit":     change("Machine/a", "Machine/c"),
		"unknown state":  change(`"done"`, `"ready"`),
	} {
		ok(t, damage())
		if name == "a link" {
			ok(t, os.Symlink(path+".x", path))
		}
		records, err := c.Records()
		if e := wantCode(t, err, "context.damaged", ""); !strings.Contains(e.Message, path) {
			t.Fatal(name, e)
		}
		if _, exists := records["Machine/a"]; exists || len(records) != 1 {
			t.Fatal(name, records)
		}
		os.Remove(path)
		os.Remove(path + ".x")
		os.Remove(c.path("second"))
		ok(t, os.WriteFile(path, good, 0o600))
	}
	must[map[string]Record](t)(c.Records())
	ok(t, os.Rename(c.path("records"), c.path("gone")))
	_, err := c.Records()
	wantCode(t, err, "context.damaged", "missing")
}

// A backup made with `cp -al` gives each file a second name. The remedy of the message is one command.
//
// Proves: CONTEXT-8
func TestFilesWithASecondName(t *testing.T) {
	s, c, _, commit := fixture(t)
	w := lock(t, c)
	ok(t, w.Put(done("Machine/a", commit, "1")))
	w.Unlock()
	out, err := exec.Command("cp", "-al", c.dir, filepath.Join(filepath.Dir(s.Base), "backup")).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	_, err = s.Open("lab")
	e := wantCode(t, err, "context.damaged", "second name")
	command := strings.Split(e.Next, "`")
	if len(command) != 3 || strings.Contains(e.Next, "chmod") {
		t.Fatal(e.Next)
	}
	if out, err := exec.Command("sh", "-c", command[1]).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	c = must[*Context](t)(s.Open("lab"))
	must[keyring.Ring](t)(c.Keyring())
	if records := must[map[string]Record](t)(c.Records()); len(records) != 1 {
		t.Fatal(records)
	}
	lock(t, c)
}

// Proves: CONTEXT-9
func TestRecordHoldsNoSecretValue(t *testing.T) {
	_, c, _, commit := fixture(t)
	w := lock(t, c)
	ok(t, w.ChangeKeyring(func(ring keyring.Ring) error {
		return ring.Set("Secret/t", keyring.Spec{Type: "token"}, map[string][]byte{"token": []byte("synthetic&value")})
	}))
	r := done("Machine/a", commit, "1")
	r.Secrets = []string{"Secret/t"}
	ok(t, w.Put(r))
	text := "login synthetic&value ok"
	for name, change := range map[string]func(*Record){
		"output":        func(r *Record) { r.Outputs = map[string]any{"text": text} },
		"fact in a map": func(r *Record) { r.Facts = map[string]any{"a": map[string]any{"b": []any{1, text}}} },
		"list of texts": func(r *Record) { r.Facts = map[string]any{"a": []string{"x", text}} },
	} {
		wrong := r
		change(&wrong)
		if err := w.Put(wrong); err == nil || !strings.Contains(err.Error(), "Secret/t") || strings.Contains(err.Error(), "synthetic&value") {
			t.Fatal(name, err)
		}
	}
	for _, failure := range []Failure{{Code: "a.b", Message: text}, {Code: "a.b", Message: "x", Detail: []string{"x", text}}} {
		failed := r
		failed.State, failed.Error = Failed, &failure
		ok(t, w.Put(failed))
		if e := must[map[string]Record](t)(c.Records())["Machine/a"].Error; e.Code != "a.b" || !strings.Contains(e.Message, "Secret/t") || e.Detail != nil {
			t.Fatal(e)
		}
	}

	// A password can be a word that is also in a name.
	ok(t, w.ChangeKeyring(func(ring keyring.Ring) error {
		return errors.Join(ring.Set("Secret/t", keyring.Spec{Type: "token"}, map[string][]byte{"token": []byte("password")}),
			ring.Give("KubernetesCluster/password/password", keyring.Spec{Type: "token"}, "KubernetesCluster/password", map[string][]byte{"token": []byte("another value")}, time.Time{}))
	}))
	r = done("KubernetesCluster/password", commit, "1")
	r.Owner, r.Needs, r.Steps = "id/KubernetesCluster/password", []string{"Machine/password"}, []string{"password"}
	r.Objects = []Object{{Step: "password", APIVersion: "v1", Kind: "Secret", Name: "kubeadmin-password"}}
	r.Secrets = []string{"KubernetesCluster/password/password"}
	r.Outputs = map[string]any{"password": "x", "a": map[string]any{"password": "x"}}
	r.Error = &Failure{Code: "secrets.password", Message: "x"}
	ok(t, w.Put(r))
}

// Proves: SECRETS-22, SECRETS-26
func TestKeyringOfAContext(t *testing.T) {
	s, c, repository, _ := fixture(t)
	w := lock(t, c)
	set := func(name, text string) error {
		return w.ChangeKeyring(func(ring keyring.Ring) error {
			return ring.Set(name, keyring.Spec{Type: "token"}, map[string][]byte{"token": []byte(text)})
		})
	}
	results := make(chan error)
	for i := range 20 {
		go func() { results <- set(fmt.Sprintf("Secret/s%d", i), "x") }()
	}
	for range 20 {
		ok(t, <-results)
	}
	if ring := must[keyring.Ring](t)(c.Keyring()); len(ring) != 20 {
		t.Fatal("parallel changes were lost:", len(ring))
	}
	if err := w.ChangeKeyring(func(ring keyring.Ring) error { clear(ring); return os.ErrInvalid }); err != os.ErrInvalid {
		t.Fatal(err)
	}
	if ring := must[keyring.Ring](t)(c.Keyring()); len(ring) != 20 {
		t.Fatal("a refused change was stored")
	}
	other := must[*Context](t)(s.Init(t.Context(), "other", repository))
	for _, name := range []string{"key", "keyring"} {
		good := must[[]byte](t)(os.ReadFile(c.path(name)))
		for what, damage := range map[string]func() error{
			"missing":    func() error { return os.Remove(c.path(name)) },
			"changed":    func() error { return os.WriteFile(c.path(name), append([]byte{good[0] ^ 1}, good[1:]...), 0o600) },
			"cut":        func() error { return os.Truncate(c.path(name), 20) },
			"readable":   func() error { return os.Chmod(c.path(name), 0o644) },
			"of another": func() error { return os.WriteFile(c.path(name), must[[]byte](t)(os.ReadFile(other.path(name))), 0o600) },
		} {
			ok(t, damage())
			_, err := c.Keyring()
			wantCode(t, err, "secrets.keyring-unreadable", c.path(""))
			if err := set("Secret/new", "x"); fail.Code(err) != "secrets.keyring-unreadable" {
				t.Fatal(name, what, err)
			}
			os.Remove(c.path(name))
			ok(t, os.WriteFile(c.path(name), good, 0o600))
		}
	}
}

// Proves: BUILD-1, CAPTURE-6
func TestInputAndCommit(t *testing.T) {
	ctx := t.Context()
	_, c, repository, commit := fixture(t)
	w := lock(t, c)
	got, files, err := c.Input(ctx)
	if err != nil || got != commit || string(must[[]byte](t)(fs.ReadFile(files, "input-files/env.yaml"))) != "a: 1\n" {
		t.Fatal(got, err)
	}
	for _, folder := range folders {
		path := filepath.Join(repository, folder, "new.yaml")
		ok(t, os.MkdirAll(filepath.Dir(path), 0o755))
		ok(t, os.WriteFile(path, nil, 0o644))
		_, _, err = c.Input(ctx)
		if e := wantCode(t, err, "input.uncommitted", "1 uncommitted"); !slices.Equal(e.Detail, []string{folder + "/new.yaml"}) {
			t.Fatal(e.Detail)
		}
		ok(t, os.Remove(path))
	}
	next := must[string](t)(w.Commit(ctx, commit, "Capture", []git.Change{{Path: "input-files/env.yaml", Data: []byte("a: 2\n")}}))
	if got, _, err = c.Input(ctx); err != nil || got != next || next == commit {
		t.Fatal(got, err)
	}
	ok(t, os.Rename(repository, repository+"2"))
	ok(t, os.Symlink(repository+"2", repository))
	_, _, err = c.Input(ctx)
	wantCode(t, err, "context.repository", "leads to")
}

// Proves: RUNBOOK-24
func TestLastChangeOfTheInput(t *testing.T) {
	ctx := t.Context()
	_, c, _, first := fixture(t)
	w := lock(t, c)
	commit := func(parent, path string) string {
		return must[string](t)(w.Commit(ctx, parent, "Change", []git.Change{{Path: path, Data: []byte(parent)}}))
	}
	notes := commit(commit(first, "README.md"), "charts/values.yaml")
	addon := commit(notes, "addons/own/addon.yaml")
	for of, want := range map[string]string{first: first, notes: first, addon: addon, commit(addon, "README.md"): addon} {
		if got, err := c.LastChange(ctx, of); err != nil || got != want {
			t.Errorf("the last change up to %s is %s, not %s: %v", of, got, want, err)
		}
	}
}

func tags(t testing.TB, repository string) []string {
	return strings.Fields(plain(t, repository, "tag", "--list"))
}

// Proves: CONTEXT-4, CONTEXT-11, CONTEXT-12, CONTEXT-13, CONTEXT-14
func TestStates(t *testing.T) {
	ctx := t.Context()
	_, c, repository, first := fixture(t)
	plain(t, repository, "tag", "-a", "-m", "of an earlier context", "bootwright/lab/4/applied")
	plain(t, repository, "tag", "bootwright/lab/999999999/applied")
	w := lock(t, c)
	digests := map[string]string{"Machine/a": "a1", "Machine/b": "b1"}
	mark := func(commit string, name string, unbuilt ...Unbuilt) State {
		t.Helper()
		s := must[State](t)(w.MarkApply(ctx, commit, digests))
		if s.Name != name || !slices.Equal(s.Unbuilt, unbuilt) || s.Commit != commit {
			t.Fatalf("%+v", s)
		}
		return s
	}
	mark(first, Incomplete, Unbuilt{"Machine/a", "", ""}, Unbuilt{"Machine/b", "", ""})
	ok(t, w.Put(done("Machine/a", first, "a1")))
	ok(t, w.Put(Record{Unit: "Machine/b", State: Failed, Error: &Failure{Code: "x"}, Built: Source{first, "b1"}}))
	mark(first, Incomplete, Unbuilt{"Machine/b", Failed, first})
	if text := plain(t, repository, "tag", "-l", "--format=%(contents)", "bootwright/lab/5/incomplete"); !strings.Contains(text, "Build: test (abc)\nTime: ") ||
		!strings.Contains(text, "Not built from this commit:\n- Machine/b (failed, built from "+first+")") || strings.Contains(text, c.ID) {
		t.Fatal(text)
	}
	ok(t, w.Put(done("Machine/b", first, "b1")))
	if s := mark(first, Applied); s.Number != 5 {
		t.Fatal(s)
	}
	if got := tags(t, repository); !slices.Equal(got, []string{"bootwright/lab/5/applied"}) {
		t.Fatal(got)
	}

	// A capture finds another value of b.
	second := must[string](t)(w.Commit(ctx, first, "Capture", []git.Change{{Path: "input-files/env.yaml", Data: []byte("a: 2\n")}}))
	digests["Machine/b"] = "b2"
	if s := must[State](t)(w.MarkCapture(ctx, second, digests)); s.Name != Captured || s.Number != 6 {
		t.Fatal(s)
	}
	b := done("Machine/b", first, "b1")
	b.Known = Source{second, "b2"}
	ok(t, w.Put(b))
	mark(second, Captured, Unbuilt{"Machine/b", Done, first})

	// Another commit without a change of any value: nothing was built, so it does not become more than it is.
	third := commitFile(t, repository, "input-files/env.yaml", "a: 2 # why\n")
	mark(third, Captured, Unbuilt{"Machine/b", Done, first})
	digests["Machine/c"] = "c1"
	mark(third, Incomplete, Unbuilt{"Machine/b", Done, first}, Unbuilt{"Machine/c", "", ""})
	ok(t, w.Put(done("Machine/c", third, "c1")))
	mark(third, Captured, Unbuilt{"Machine/b", Done, first})
	ok(t, w.Put(done("Machine/b", third, "b2")))
	digests["Machine/c"] = "" // it is built from this commit, and something is still missing
	mark(third, Incomplete, Unbuilt{"Machine/c", Done, third})
	digests["Machine/c"] = "c1"
	last := mark(third, Applied)

	// An applied commit keeps its tag, also when a unit is gone.
	ok(t, w.Drop("Machine/c"))
	if s := must[State](t)(w.MarkApply(ctx, third, digests)); s.Name != Applied || s.Number != last.Number {
		t.Fatal(s)
	}
	states := must[[]State](t)(c.States(ctx))
	if len(states) != 3 || states[0].Number != 7 || states[0].Commit != third || states[1].Name != Captured || states[2].Commit != first || states[2].Time.IsZero() || states[2].Build != "test (abc)" {
		t.Fatalf("%+v", states)
	}

	// The operator threw tags and history away.
	for _, tag := range tags(t, repository) {
		plain(t, repository, "tag", "-d", tag)
	}
	plain(t, repository, "tag", "bootwright/lab/7/incomplete")
	plain(t, repository, "checkout", "-q", "--orphan", "new")
	fourth := commitFile(t, repository, "input-files/env.yaml", "a: 4\n")
	plain(t, repository, "branch", "-D", "main")
	plain(t, repository, "reflog", "expire", "--expire=now", "--all")
	plain(t, repository, "gc", "-q", "--prune=now")
	mark(fourth, Incomplete, Unbuilt{"Machine/c", "", ""})
	if got := tags(t, repository); !slices.Equal(got, []string{"bootwright/lab/5/applied", "bootwright/lab/6/captured", "bootwright/lab/7/applied", "bootwright/lab/8/incomplete"}) {
		t.Fatal(got)
	}
	plain(t, repository, "fsck", "--strict")
	if files := must[fs.FS](t)(c.Files(ctx, second)); string(must[[]byte](t)(fs.ReadFile(files, "input-files/env.yaml"))) != "a: 2\n" {
		t.Fatal("another file")
	}
	if date := must[time.Time](t)(c.Date(ctx, second)); fmt.Sprint(date.Unix()) != plain(t, repository, "show", "--no-patch", "--format=%ct", second) {
		t.Fatal(date)
	}
	for _, commit := range []string{"HEAD", "--all", strings.Repeat("1", 40)} {
		if _, err := c.Date(ctx, commit); err == nil {
			t.Fatal(commit)
		}
	}
	ok(t, os.Rename(c.path("commits.git/HEAD"), c.path("commits.git/HEAD2")))
	_, err := c.States(ctx)
	wantCode(t, err, "context.damaged", "commits.git")
}

// Git writes the names of one change one after the other. When it is killed there, one number has two tags.
//
// Proves: CONTEXT-14
func TestTwoTagsOfOneNumber(t *testing.T) {
	ctx := t.Context()
	_, c, repository, commit := fixture(t)
	w := lock(t, c)
	digests := map[string]string{"Machine/a": "1"}
	must[State](t)(w.MarkApply(ctx, commit, digests))
	kept := must[*git.Repo](t)(c.kept(ctx))
	stale := must[[]git.Tag](t)(kept.Tags(ctx, c.prefix()))[0]
	ok(t, w.Put(done("Machine/a", commit, "1")))
	must[State](t)(w.MarkApply(ctx, commit, digests))
	for _, repo := range []*git.Repo{kept, must[*git.Repo](t)(c.input(ctx))} {
		ok(t, repo.SetTags(ctx, map[string]string{stale.Name: stale.ID}))
	}
	if states := must[[]State](t)(c.States(ctx)); len(states) != 1 || states[0].Name != Applied {
		t.Fatal(states)
	}
	if s := must[State](t)(w.MarkApply(ctx, commit, digests)); s.Name != Applied || s.Number != 1 {
		t.Fatal(s)
	}
	for _, path := range []string{repository, c.path("commits.git")} {
		if got := tags(t, path); !slices.Equal(got, []string{"bootwright/lab/1/applied"}) {
			t.Fatal(path, got)
		}
	}
	early, late := State{Number: 1, Name: Captured, Time: time.Unix(1, 0)}, State{Number: 1, Name: Incomplete, Time: time.Unix(2, 0)}
	if newerFirst(late, early) >= 0 {
		t.Fatal("the later one counts")
	}
	late.Time = early.Time
	if newerFirst(late, early) >= 0 {
		t.Fatal("the one that promises less counts")
	}
}

// A capture of values that need no other build still proves nothing about a build.
func TestCaptureNeverCountsAsBuilt(t *testing.T) {
	_, c, repository, first := fixture(t)
	w := lock(t, c)
	ok(t, w.Put(done("Machine/a", first, "a1")))
	digests := map[string]string{"Machine/a": "a1"}
	second := commitFile(t, repository, "gitops-repos/apps/x.yaml", "x\n")
	for _, mark := range []func() (State, error){
		func() (State, error) { return w.MarkCapture(t.Context(), second, digests) },
		func() (State, error) { return w.MarkApply(t.Context(), second, digests) },
	} {
		if s := must[State](t)(mark()); s.Name != Captured {
			t.Fatal(s)
		}
	}
	ok(t, w.Put(done("Machine/a", second, "a1")))
	if s := must[State](t)(w.MarkApply(t.Context(), second, digests)); s.Name != Applied {
		t.Fatal(s)
	}
}

// Proves: CONTEXT-20
func TestLogs(t *testing.T) {
	_, c, _, _ := fixture(t)
	running := c.Logs("apply")
	defer running.Close()
	file, name, err := running.New("AddonBinding/x on KubernetesCluster/west", "approve-install-plan.py")
	ok(t, err)
	must[int](t)(file.WriteString("hello\n"))
	ok(t, file.Close())
	unused := c.Logs("status")
	defer unused.Close()
	for range 25 {
		l := c.Logs("machine power")
		f, _, err := l.New("Machine/a", "power")
		ok(t, err)
		f.Close()
		l.Close()
	}
	all := must[[]Log](t)(c.FindLogs(""))
	if len(all) != 21 { // the running one, and the last 20
		t.Fatal(len(all))
	}
	found := must[[]Log](t)(c.FindLogs("AddonBinding/x on KubernetesCluster/west"))
	if len(found) != 1 || found[0].Name != name || found[0].Command != "apply" || found[0].Operation != "approve-install-plan.py" || time.Since(found[0].Started) > time.Minute {
		t.Fatalf("%+v", found)
	}
	if text := string(must[[]byte](t)(os.ReadFile(c.LogPath(name)))); !strings.HasSuffix(text, "\nhello\n") {
		t.Fatal(text)
	}
	if info := must[fs.FileInfo](t)(os.Stat(c.LogPath(name))); info.Mode() != 0o600 {
		t.Fatal(info.Mode())
	}
	if _, _, err := running.New("../x", "create"); err == nil {
		t.Fatal("an unsafe name")
	}
	if _, _, err := running.New("Machine/x", "../create"); err == nil {
		t.Fatal("an unsafe name")
	}
	running.Close()
	f, _, err := unused.New("Machine/b", "read")
	ok(t, err)
	f.Close()
	unused.Close()
	if found = must[[]Log](t)(c.FindLogs("AddonBinding/x on KubernetesCluster/west")); len(found) != 0 {
		t.Fatal("the oldest command is still there")
	}
}

// Proves: CONTEXT-20
func TestTheLogsOfALookGo(t *testing.T) {
	_, c, _, _ := fixture(t)
	begin := func(command string) *Logs {
		l := c.Logs(command)
		f, _, err := l.New("Machine/a", "read")
		ok(t, err)
		f.Close()
		return l
	}
	c.Logs("plan").Drop() // it made no call
	for range keptCommands {
		begin("apply").Close()
	}
	before := must[[]Log](t)(c.FindLogs(""))
	look := begin("plan")
	if all := must[[]Log](t)(c.FindLogs("Machine/a")); len(all) != keptCommands+1 {
		t.Fatalf("%+v", all)
	}
	look.Drop()
	look.Drop()
	if after := must[[]Log](t)(c.FindLogs("")); len(after) != keptCommands || !slices.Equal(after, before) {
		t.Fatalf("%+v", after)
	}
	if left := must[[]fs.DirEntry](t)(os.ReadDir(c.LogPath("."))); len(left) != keptCommands {
		t.Fatal(left)
	}

	nothing := filepath.Dir(before[0].Name) + "/0002-x-read.log" // `New` has not written its first line yet
	ok(t, os.WriteFile(c.LogPath(nothing), nil, 0o600))
	if all := must[[]Log](t)(c.FindLogs("")); len(all) != keptCommands {
		t.Errorf("a log without anything in it: %+v", all)
	}
	ok(t, os.Remove(c.LogPath(nothing)))
	if l, there := c.readLog(nothing); there {
		t.Errorf("a log that is gone: %+v", l)
	}

	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for range 300 {
			begin("plan").Drop()
		}
	}()
	for running := true; running; {
		select {
		case <-ended:
			running = false
		default:
		}
		for _, l := range must[[]Log](t)(c.FindLogs("")) {
			if l.Command == "" {
				t.Errorf("a log that is gone, or that has nothing in it yet: %+v", l)
				running = false
			}
		}
	}
	<-ended // it must not use t after this test
}

// A command that only reads never sees a context as damaged, and never misses a record, while another one writes.
//
// Proves: CONTEXT-5, CONTEXT-8
func TestReadingWhileAnotherCommandWrites(t *testing.T) {
	_, c, _, commit := fixture(t)
	w := lock(t, c)
	ok(t, w.Put(done("Machine/a", commit, "1")))
	stop := time.Now().Add(time.Second)
	ended := make(chan error, 1)
	go func() {
		var err error
		for err == nil && time.Now().Before(stop) {
			err = errors.Join(w.Put(done("Machine/a", commit, "2")), w.ChangeKeyring(func(keyring.Ring) error { return nil }))
		}
		ended <- err
	}()
	for time.Now().Before(stop) {
		if records := must[map[string]Record](t)(c.Records()); len(records) != 1 {
			t.Fatal("the record is missing")
		}
		must[keyring.Ring](t)(c.Keyring())
	}
	ok(t, <-ended)

	// btrfs leaves a file out of a list when it gets a new name meanwhile. So both sides wait for each other.
	for how, do := range map[int]func() error{
		unix.LOCK_SH: func() error { return w.Put(done("Machine/a", commit, "3")) },
		unix.LOCK_EX: func() error { _, err := c.Records(); return err },
	} {
		folder := must[*os.File](t)(git.LockFolder(c.path("records"), how))
		go func() { ended <- do() }()
		select {
		case <-ended:
			t.Fatal("nobody waited for", how)
		case <-time.After(100 * time.Millisecond):
		}
		folder.Close()
		ok(t, <-ended)
	}
}

// A command that reads was stopped with Ctrl-Z, and keeps its locks. Another one waits for a moment only: at its start it
// refuses, and in the middle of its work it goes on.
//
// Proves: CONTEXT-5, CONTEXT-13
func TestCommandsBesideAStoppedReader(t *testing.T) {
	s, first, repository, commit := fixture(t)
	second := must[*Context](t)(s.Init(t.Context(), "second", repository))
	works := lock(t, second)
	for _, path := range []string{first.path("commits.git"), second.path("records"), second.path("commits.git")} {
		folder := must[*os.File](t)(git.LockFolder(path, unix.LOCK_SH))
		defer folder.Close()
	}
	begin := make(chan error, 1)
	go func() { _, err := first.Lock("apply"); begin <- err }()
	middle := make(chan error, 1)
	go func() {
		_, err := works.MarkApply(t.Context(), commit, map[string]string{"Machine/a": "1"})
		middle <- errors.Join(err, works.Put(done("Machine/a", commit, "1")))
	}()
	limit := time.After(30 * time.Second)
	for range 2 {
		select {
		case err := <-begin:
			e := wantCode(t, err, "context.busy", fmt.Sprintf("the process %d works on the context lab", os.Getpid()))
			if !strings.Contains(e.Next, "Ctrl-Z") {
				t.Fatal(e.Next)
			}
		case err := <-middle:
			ok(t, err)
		case <-limit:
			t.Fatal("a command waits for a reader that was stopped")
		}
	}
	if command, _ := first.Running(); command != "" {
		t.Fatal("the refused command still has the lock")
	}
}

// Proves: CONTEXT-5
func TestLockFileOfAKilledCommand(t *testing.T) {
	_, c, _, _ := fixture(t)
	ok(t, os.WriteFile(c.path("lock"), fmt.Appendf(nil, `{"command":"apply","pid":%d,"started":"2026-01-01T00:00:00Z"}`, os.Getpid()), 0o600))
	if command, _ := c.Running(); command != "" {
		t.Fatal("nobody has the lock, but this command runs:", command)
	}
	// For a moment `status` has the lock, to look at it.
	f := must[*os.File](t)(os.Open(c.path("lock")))
	ok(t, unix.Flock(int(f.Fd()), unix.LOCK_SH))
	time.AfterFunc(10*time.Millisecond, func() { f.Close() })
	lock(t, c)
}

// The power went while Git wrote a state.
//
// Proves: CONTEXT-11, CONTEXT-14
func TestLocksThatGitLeft(t *testing.T) {
	ctx := t.Context()
	_, c, repository, commit := fixture(t)
	digests := map[string]string{"Machine/a": "1"}
	folder := "refs/tags/bootwright/lab/1"
	for _, name := range []string{"packed-refs.lock", folder + "/incomplete.lock"} {
		ok(t, os.MkdirAll(filepath.Dir(c.path("commits.git/"+name)), 0o700))
		ok(t, os.WriteFile(c.path("commits.git/"+name), nil, 0o600))
	}
	w := lock(t, c)
	must[State](t)(w.MarkApply(ctx, commit, digests))

	// In the repository of the operator another Git can work, so Bootwright only names the file.
	ok(t, w.Put(done("Machine/a", commit, "1")))
	left := filepath.Join(repository, ".git", folder, "applied.lock")
	ok(t, os.WriteFile(left, nil, 0o600))
	_, err := w.MarkApply(ctx, commit, digests)
	if e := wantCode(t, err, "context.repository", left); !strings.Contains(e.Next, "Delete this file") {
		t.Fatal(e.Next)
	}
	ok(t, os.Remove(left))
	must[State](t)(w.MarkApply(ctx, commit, digests))
}

// Proves: CONTEXT-4
func TestKeptCopyHasTheWholeHistory(t *testing.T) {
	_, c, repository, first := fixture(t)
	second := commitFile(t, repository, "input-files/env.yaml", "a: 2\n")
	ok(t, os.MkdirAll(filepath.Join(repository, ".git/info"), 0o755))
	ok(t, os.WriteFile(filepath.Join(repository, ".git/info/grafts"), []byte(second+"\n"), 0o644)) // it says: no parent
	must[State](t)(lock(t, c).MarkApply(t.Context(), second, map[string]string{"Machine/a": "1"}))
	kept := must[*git.Repo](t)(c.kept(t.Context()))
	if has := must[map[string]bool](t)(kept.Has(t.Context(), first)); !has[first] {
		t.Fatal("the copy lacks the first commit")
	}
}

// Proves: CONTEXT-20
func TestLogsAfterTheClockWentBack(t *testing.T) {
	_, c, _, _ := fixture(t)
	for i := range keptCommands {
		ok(t, os.Mkdir(c.LogPath(time.Now().UTC().Add(3*time.Hour+time.Duration(i)*time.Second).Format(logTime)+"-plan"), 0o700))
	}
	for _, command := range []string{"apply", "status"} {
		l := c.Logs(command)
		f, _, err := l.New("Machine/a", "read")
		ok(t, err)
		f.Close()
		l.Close()
	}
	all := must[[]Log](t)(c.FindLogs(""))
	if len(all) != 2 || all[0].Command != "apply" || all[1].Command != "status" || time.Since(all[1].Started) > time.Minute {
		t.Fatalf("%+v", all)
	}
}
