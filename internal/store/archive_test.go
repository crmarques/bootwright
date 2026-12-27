package store

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

var passphrase = []byte("synthetic passphrase")

// filled is a context with a record, values of each origin and two states.
func filled(t testing.TB) (s Store, c *Context, repository, last string) {
	t.Helper()
	s, c, repository, first := fixture(t)
	w := lock(t, c)
	digests := map[string]string{"KubernetesCluster/hub": "1"}
	must[State](t)(w.MarkApply(t.Context(), first, digests))
	last = commitFile(t, repository, "input-files/env.yaml", "a: 2\n")
	must[State](t)(w.MarkApply(t.Context(), last, digests))
	ok(t, w.ChangeKeyring(func(ring keyring.Ring) error {
		token := func(text string) map[string][]byte { return map[string][]byte{"token": []byte(text)} }
		if _, err := ring.Generate(map[string]keyring.Spec{"made": {Type: "token", Generate: &keyring.Generate{Bytes: 32}}}, "made"); err != nil {
			return err
		}
		if err := ring.Set("Secret/given", keyring.Spec{Type: "token"}, token("given")); err != nil {
			return err
		}
		if err := ring.Give("Secret/filled", keyring.Spec{Type: "token"}, "KubernetesCluster/hub", token("filled"), time.Time{}); err != nil {
			return err
		}
		return ring.Give("KubernetesCluster/hub/login", keyring.Spec{Type: "token"}, "KubernetesCluster/hub", token("login"), time.Time{})
	}))
	r := done("KubernetesCluster/hub", last, "1")
	r.Secrets = []string{"Secret/filled", "KubernetesCluster/hub/login"}
	ok(t, w.Put(r))
	must[State](t)(w.MarkApply(t.Context(), last, digests))
	w.Unlock()
	return s, c, repository, last
}

func export(t testing.TB, c *Context) string {
	t.Helper()
	w := must[*Writer](t)(c.Lock("export"))
	defer w.Unlock()
	file := filepath.Join(t.TempDir(), "lab.export")
	ok(t, w.Export(t.Context(), file, passphrase))
	return file
}

func content(t testing.TB, c *Context) (records map[string]Record, ring keyring.Ring, states []State) {
	t.Helper()
	return must[map[string]Record](t)(c.Records()), must[keyring.Ring](t)(c.Keyring()), must[[]State](t)(c.States(t.Context()))
}

func same(t testing.TB, a, b *Context) {
	t.Helper()
	recordsA, ringA, statesA := content(t, a)
	recordsB, ringB, statesB := content(t, b)
	for _, pair := range [][2]any{{recordsA, recordsB}, {ringA, ringB}, {statesA, statesB}} {
		if one, other := must[[]byte](t)(encode(pair[0])), must[[]byte](t)(encode(pair[1])); !bytes.Equal(one, other) {
			t.Fatalf("%s\n%s", one, other)
		}
	}
	if a.ID != b.ID || a.Name != b.Name {
		t.Fatal(a, b)
	}
}

// Proves: CONTEXT-15, CONTEXT-16
func TestExportAndImport(t *testing.T) {
	ctx := t.Context()
	s, c, repository, last := filled(t)
	file := export(t, c)
	if data := must[[]byte](t)(os.ReadFile(file)); bytes.Contains(data, []byte(c.ID)) || bytes.Contains(data, []byte("KubernetesCluster")) {
		t.Fatal("the export is readable")
	}
	if info := must[fs.FileInfo](t)(os.Stat(file)); info.Mode() != 0o600 {
		t.Fatal(info.Mode())
	}
	w := must[*Writer](t)(c.Lock("export"))
	wantCode(t, w.Export(ctx, file, passphrase), "cli.usage", "exists already")
	wantCode(t, w.Export(ctx, file+"2", nil), "cli.usage", "empty passphrase")
	w.Unlock()

	_, _, err := s.Import(ctx, file, repository, passphrase, nil)
	wantCode(t, err, "context.exists", "lab")

	// Another controller, with the repository or without it.
	for _, path := range []string{repository, filepath.Join(filepath.Dir(repository), "new"), "empty"} {
		if path == "empty" {
			path = filepath.Join(filepath.Dir(repository), "empty")
			ok(t, os.Mkdir(path, 0o755))
			plain(t, path, "init", "-q", "-b", "work")
		}
		other := Store{Base: filepath.Join(t.TempDir(), "base"), User: os.Getuid(), Build: "other"}
		got, state, err := other.Import(ctx, file, path, passphrase, nil)
		ok(t, err)
		same(t, c, got)
		if state.Commit != last || state.Number != 2 || got.Repository != path || must[string](t)(got.Head(ctx)) != last || got.ExportNote() != nil {
			t.Fatal(path, state, got.ExportNote())
		}
		if names := tags(t, path); !slices.Equal(names, []string{"bootwright/lab/1/incomplete", "bootwright/lab/2/applied"}) {
			t.Fatal(names)
		}
		if status := plain(t, path, "status", "--porcelain"); status != "" {
			t.Fatal(status)
		}
		reopened := must[*Context](t)(other.Open("lab"))
		if state := must[State](t)(lock(t, reopened).MarkApply(ctx, last, map[string]string{"KubernetesCluster/hub": "1"})); state.Name != Applied || state.Number != 2 {
			t.Fatal(state)
		}
	}

	// One id is one context, also under another name.
	ok(t, os.Rename(s.folder("lab"), s.folder("moved")))
	about := must[[]byte](t)(os.ReadFile(filepath.Join(s.folder("moved"), "context.json")))
	ok(t, os.WriteFile(filepath.Join(s.folder("moved"), "context.json"), bytes.Replace(about, []byte(`"lab"`), []byte(`"moved"`), 1), 0o600))
	_, _, err = s.Import(ctx, file, repository, passphrase, nil)
	wantCode(t, err, "context.exists", "moved")
}

// again is a rebuild for an input that declares what filled sets.
func again(number int) *Rebuild {
	return &Rebuild{State: number, Declared: func(fs.FS) ([]string, error) {
		return []string{"Secret/made", "Secret/given", "Secret/filled", "Secret/other"}, nil
	}}
}

// Proves: CONTEXT-17
func TestRebuildTakesOnlyDeclaredValues(t *testing.T) {
	_, c, _, last := filled(t)
	file := export(t, c)
	s, fresh := elsewhere(t)
	rebuild := &Rebuild{Declared: func(files fs.FS) ([]string, error) {
		if text := must[[]byte](t)(fs.ReadFile(files, "input-files/env.yaml")); string(text) != "a: 2\n" {
			t.Fatalf("the input of another state: %q", text)
		}
		return []string{"Secret/given"}, nil
	}}
	got, state, err := s.Import(t.Context(), file, fresh, passphrase, rebuild)
	ok(t, err)
	if ring := must[keyring.Ring](t)(got.Keyring()); state.Commit != last || len(ring) != 1 || ring["Secret/given"].Parts == nil || !slices.Equal(rebuild.Left, []string{"Secret/made"}) {
		t.Fatal(state, slices.Collect(maps.Keys(ring)), rebuild.Left)
	}
	// Nobody can say what an input declares that cannot be read.
	s, fresh = elsewhere(t)
	_, _, err = s.Import(t.Context(), file, fresh, passphrase, &Rebuild{Declared: func(fs.FS) ([]string, error) { return nil, fail.New("input.invalid", "x") }})
	if e := wantCode(t, err, "input.invalid", last); !slices.Equal(e.Detail, []string{"x (input.invalid)"}) || !strings.Contains(e.Next, "--state") {
		t.Fatal(e.Detail, e.Next)
	}
	if left := must[[]os.DirEntry](t)(os.ReadDir(s.contexts())); len(left) != 0 {
		t.Fatal(left)
	}
	// Of the repository only an empty one stays, and the next import fills it.
	_, _, err = s.Import(t.Context(), file, fresh, passphrase, again(0))
	ok(t, err)
}

// Proves: CONTEXT-17
func TestImportForARebuild(t *testing.T) {
	ctx := t.Context()
	_, c, repository, last := filled(t)
	file := export(t, c)
	stranger := t.TempDir()
	plain(t, stranger, "init", "-q", "-b", "main")
	commitFile(t, stranger, "input-files/x.yaml", "x\n")
	other := Store{Base: filepath.Join(t.TempDir(), "base"), User: os.Getuid()}
	_, _, err := other.Import(ctx, file, stranger, passphrase, again(0))
	wantCode(t, err, "context.repository", last)
	if list := must[[]Entry](t)(other.List()); len(list) != 0 {
		t.Fatal(list)
	}
	fresh := filepath.Join(filepath.Dir(repository), "new")
	got, state, err := other.Import(ctx, file, fresh, passphrase, again(0))
	ok(t, err)
	records, ring, states := content(t, got)
	if got.ID == c.ID || state.Commit != last || state.Name != Applied || len(records) != 0 || len(states) != 0 || len(ring) != 2 || string(ring["Secret/given"].Parts["token"]) != "given" || ring["Secret/made"].Type == "" {
		t.Fatal(got.ID, records, states, len(ring))
	}
	if input, _, err := got.Input(ctx); err != nil || input != last {
		t.Fatal(input, err)
	}
	if left := must[[]string](t)(filepath.Glob(got.path(".*"))); len(left) != 0 {
		t.Fatal(left)
	}
	if fail.Code(got.ExportNote()) != "context.export-due" {
		t.Fatal("a rebuilt context was never exported")
	}
}

// Proves: CONTEXT-15
func TestDamagedExport(t *testing.T) {
	s, c, repository, _ := filled(t)
	good := must[[]byte](t)(os.ReadFile(export(t, c)))
	ok(t, s.remove(t.Context(), "lab", true))
	file := filepath.Join(t.TempDir(), "x")
	try := func(data, pass []byte, text string) {
		t.Helper()
		ok(t, os.WriteFile(file, data, 0o600))
		_, _, err := s.Import(t.Context(), file, repository, pass, nil)
		wantCode(t, err, "context.export-unreadable", text)
	}
	try(good, []byte("wrong"), "passphrase")
	try(good, nil, "passphrase")
	try(nil, passphrase, "no export")
	try([]byte("text"), passphrase, "no export")
	try(bytes.Replace(good, []byte("export 1"), []byte("export 2"), 1), passphrase, "another build")
	for _, size := range []int{len(magic), len(magic) + saltSize + 40, len(good) / 2, len(good) - 1} {
		try(good[:size], passphrase, "damaged")
	}
	try(append(bytes.Clone(good), 0), passphrase, "damaged")
	for _, at := range []int{len(magic), len(magic) + saltSize, len(good) / 2, len(good) - 33, len(good) - 1} {
		bad := bytes.Clone(good)
		bad[at] ^= 1
		try(bad, passphrase, "damaged")
	}
	if list := must[[]Entry](t)(s.List()); len(list) != 0 {
		t.Fatal(list)
	}
	// Whoever changes a file on purpose also makes a new checksum. Then the encryption refuses it.
	for _, at := range []int{len(magic), len(magic) + saltSize, len(good) / 2, len(good) - 33} {
		forged := bytes.Clone(good[:len(good)-sha256.Size])
		forged[at] ^= 1
		sum := sha256.Sum256(forged)
		try(append(forged, sum[:]...), passphrase, "passphrase")
	}
	ok(t, os.WriteFile(file, good, 0o600))
	_, _, err := s.Import(t.Context(), file, repository, passphrase, nil)
	ok(t, err)
}

// Proves: CONTEXT-18
func TestExportNote(t *testing.T) {
	_, c, _, commit := fixture(t)
	due := func(want bool, text string) {
		t.Helper()
		if note := c.ExportNote(); (note != nil) != want || want && note.Code != "context.export-due" || want && !bytes.Contains([]byte(note.Message), []byte(text)) {
			t.Fatal(note)
		}
	}
	due(false, "")
	w := lock(t, c)
	ok(t, w.ChangeKeyring(func(ring keyring.Ring) error {
		return ring.Set("Secret/t", keyring.Spec{Type: "token"}, map[string][]byte{"token": []byte("x")})
	}))
	due(true, "never")
	ok(t, w.Export(t.Context(), filepath.Join(t.TempDir(), "a"), passphrase))
	due(false, "")
	ok(t, w.Put(done("Machine/a", commit, "1")))
	due(true, "changed after")
	ok(t, w.Export(t.Context(), filepath.Join(t.TempDir(), "b"), passphrase))
	due(false, "")
	// Also when nothing is left, the last export still holds what is gone.
	ok(t, w.ChangeKeyring(func(ring keyring.Ring) error { delete(ring, "Secret/t"); return nil }))
	ok(t, w.Drop("Machine/a"))
	due(true, "changed after")
	ok(t, w.Export(t.Context(), filepath.Join(t.TempDir(), "c"), passphrase))
	due(false, "")
}

func elsewhere(t *testing.T) (s Store, folder string) {
	root := must[string](t)(filepath.EvalSymlinks(t.TempDir()))
	return Store{Base: filepath.Join(root, "base"), User: os.Getuid(), Build: "other"}, filepath.Join(root, "new")
}

// Proves: CONTEXT-16
func TestImportRefusesAnotherRepository(t *testing.T) {
	ctx := t.Context()
	_, c, repository, last := filled(t)
	file := export(t, c)
	other, _ := elsewhere(t)
	refused := func(repository, text string) {
		t.Helper()
		before := plain(t, repository, "for-each-ref")
		_, _, err := other.Import(ctx, file, repository, passphrase, nil)
		wantCode(t, err, "context.repository", text)
		if list := must[[]Entry](t)(other.List()); len(list) != 0 || plain(t, repository, "for-each-ref") != before {
			t.Fatal("something was changed")
		}
	}
	stranger := t.TempDir()
	plain(t, stranger, "init", "-q", "-b", "main")
	commitFile(t, stranger, "input-files/x.yaml", "x\n")
	refused(stranger, "does not hold the commit "+last)

	plain(t, repository, "tag", "-f", "bootwright/lab/1/applied", last)
	refused(repository, "bootwright/lab/1/applied to the commit "+last)
	plain(t, repository, "tag", "-d", "bootwright/lab/1/applied")
	commitFile(t, repository, "input-files/env.yaml", "a: 3\n") // a draft after the last state changes nothing
	if _, state, err := other.Import(ctx, file, repository, passphrase, nil); err != nil || state.Commit != last {
		t.Fatal(state, err)
	}
}

// Proves: CONTEXT-14
func TestOldExportLeavesOneStatePerCommit(t *testing.T) {
	ctx := t.Context()
	s, c, repository, _ := filled(t)
	file := export(t, c)
	third := commitFile(t, repository, "input-files/env.yaml", "a: 3\n")
	digests := map[string]string{"KubernetesCluster/hub": "1", "Machine/new": "n"}
	w := lock(t, c)
	must[State](t)(w.MarkApply(ctx, third, digests))
	w.Unlock()
	ok(t, s.remove(ctx, "lab", true))
	got, _, err := s.Import(ctx, file, repository, passphrase, nil)
	ok(t, err)
	must[State](t)(lock(t, got).MarkApply(ctx, third, digests))
	if names := plain(t, repository, "tag", "--points-at", third); names != "bootwright/lab/4/incomplete" {
		t.Fatal(names)
	}
}

// Proves: CONTEXT-17
func TestRebuildOfOneState(t *testing.T) {
	ctx := t.Context()
	_, c, repository, last := filled(t)
	token := map[string][]byte{"token": []byte("by hand")}
	w := lock(t, c)
	ok(t, w.ChangeKeyring(func(ring keyring.Ring) error { // the operator replaced what a unit gave
		return errors.Join(ring.Set("Secret/filled", keyring.Spec{Type: "token"}, token), ring.Set("KubernetesCluster/hub/login", keyring.Spec{Type: "token"}, token))
	}))
	third := commitFile(t, repository, "input-files/env.yaml", "a: 3\n")
	must[State](t)(w.MarkApply(ctx, third, map[string]string{"Machine/new": "n"}))
	w.Unlock()
	file := export(t, c)

	other, fresh := elsewhere(t)
	_, _, err := other.Import(ctx, file, fresh, passphrase, again(0))
	if e := wantCode(t, err, "cli.usage", "`incomplete`"); len(e.Detail) != 3 || !strings.HasPrefix(e.Detail[1], "2 applied, commit "+last[:12]) {
		t.Fatal(e.Detail)
	}
	_, _, err = other.Import(ctx, file, fresh, passphrase, again(9))
	if e := wantCode(t, err, "cli.unknown", "no state 9"); len(e.Detail) != 3 {
		t.Fatal(e.Detail)
	}
	if _, err := os.Lstat(fresh); err == nil {
		t.Fatal("a refused import made the repository")
	}
	// The next `apply` builds what is checked out, so that must be the state.
	_, _, err = other.Import(ctx, file, repository, passphrase, again(2))
	wantCode(t, err, "context.repository", third+" checked out, and not "+last)
	got, state, err := other.Import(ctx, file, fresh, passphrase, again(2))
	ok(t, err)
	if head := must[string](t)(got.Head(ctx)); state.Number != 2 || head != last {
		t.Fatal(state, head)
	}
	if ring := must[keyring.Ring](t)(got.Keyring()); len(ring) != 2 || ring["Secret/given"].Parts == nil || ring["Secret/made"].Parts == nil {
		t.Fatal(slices.Collect(maps.Keys(ring)))
	}
	// The number of an `incomplete` state is a choice of the operator.
	other, fresh = elsewhere(t)
	if _, state, err = other.Import(ctx, file, fresh, passphrase, again(3)); err != nil || state.Commit != third {
		t.Fatal(state, err)
	}
}

// Proves: CONTEXT-15
func TestUnknownPartOfAnExport(t *testing.T) {
	_, c, repository, _ := filled(t)
	plainText := must[[]byte](t)(readExport(export(t, c), passphrase))
	for old, more := range map[string]string{`"type": "token",`: `"later": 1,`, `"unit":`: `"later": 1,`, `"objects":`: `"later": 1,`} {
		file := filepath.Join(t.TempDir(), "x")
		changed := bytes.Replace(plainText, []byte(old), []byte(more+old), 1)
		if bytes.Equal(changed, plainText) {
			t.Fatal(old)
		}
		ok(t, os.WriteFile(file, seal(changed, passphrase), 0o600))
		other, _ := elsewhere(t)
		_, _, err := other.Import(t.Context(), file, repository, passphrase, nil)
		wantCode(t, err, "context.export-unreadable", "not as Bootwright wrote it")
	}
}

// Import takes no record that a later command would refuse.
//
// Proves: CONTEXT-8, CONTEXT-16
func TestRecordsOfAnExportThatCannotBeUsed(t *testing.T) {
	_, c, repository, last := filled(t)
	plainText := must[[]byte](t)(readExport(export(t, c), passphrase))
	for text, more := range map[string]Record{
		"twice":          {Format: format, Unit: "KubernetesCluster/hub", State: Done},
		"another format": {Format: 1, Unit: "Machine/a", State: Done},
		"unknown":        {Format: format, Unit: "Machine/a", State: "ready"},
		"cannot be the":  {Format: format, Unit: "../a", State: Done},
	} {
		a := must[*archive](t)(unpack(plainText))
		more.Built, more.Known = Source{last, "1"}, Source{last, "1"}
		a.Records = append(a.Records, more)
		file := filepath.Join(t.TempDir(), "x")
		ok(t, os.WriteFile(file, seal(must[[]byte](t)(encode(a)), passphrase), 0o600))
		other, _ := elsewhere(t)
		_, _, err := other.Import(t.Context(), file, repository, passphrase, nil)
		wantCode(t, err, "context.export-unreadable", text)
	}
}
