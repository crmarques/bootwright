package capture

import (
	"context"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/git"
	"github.com/crmarques/bootwright/internal/yamltext"
)

type in = map[string]any

// example is one case of testdata/example.yaml, which says what the fields mean.
type example struct {
	Name       string
	Edits      []edit
	ByHand     []edit `yaml:"byHand"`
	Git        []edit
	Only       []string
	Real       []real
	Changes    map[string]string
	Left       map[string][]string
	Edited     map[string]bool
	Refused    string
	Alone      bool
	NotChecked []string `yaml:"notChecked"`
}

type edit struct{ File, Old, Now string }

type real struct {
	Units []string
	At    string
	Value any
	List  *struct {
		Set  map[string]any
		Add  []any
		Drop []string
	}
}

func loadExample(files fs.FS) (*input.Model, error) {
	set, err := definition.Load(bootwright.Files, files)
	if err != nil {
		return nil, err
	}
	return input.Load(files, set, plan.Order)
}

func edited(t *testing.T, files fs.FS, folder string, edits []edit) fs.FS {
	t.Helper()
	for _, e := range edits {
		file := folder + e.File
		data, err := fs.ReadFile(files, file)
		if err != nil || strings.Count(string(data), e.Old) != 1 {
			t.Fatalf("%s has %q %d times: %v", file, e.Old, strings.Count(string(data), e.Old), err)
		}
		if files, err = with(files, []git.Change{{Path: file, Data: []byte(strings.Replace(string(data), e.Old, e.Now, 1))}}); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

// resolved gives a run as a build does it, with made-up facts.
func resolved(files fs.FS, model *input.Model, run *input.Run) *addon.Run {
	return addon.New(model, run, files, func(id string) map[string]any {
		_, name, _ := strings.Cut(id, "/")
		return in{"name": name, "appsDomain": "apps." + name + ".example.test", "blockStorageClass": "block",
			"databaseHost": "database", "redisHost": "redis", "bucketPrefix": "prefix"}
	})
}

// handedOver gives the input with what the hand-over puts into the repositories.
func handedOver(t *testing.T, files fs.FS, model *input.Model) fs.FS {
	t.Helper()
	var changes []git.Change
	for _, run := range model.Runs {
		r := resolved(files, model, run)
		for _, s := range r.InGit() {
			all, err := r.Files(s, nil)
			if err != nil {
				t.Fatal(err)
			}
			for name, data := range all {
				changes = append(changes, git.Change{Path: "gitops-repos/" + r.Git.Name + "/" + name, Data: data})
			}
		}
	}
	files, err := with(files, changes)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// looked gives a look at a platform on which every unit is done, and gives the real values. No module runs.
func looked(t *testing.T, before *input.Model, files fs.FS, only []string, values []real) *look {
	t.Helper()
	model, err := loadExample(files)
	if err != nil {
		t.Fatal(everything(err))
	}
	built, err := plan.Make(before, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	records := map[string]store.Record{}
	for _, u := range built.Units {
		records[u.ID] = store.Record{Unit: u.ID, State: store.Done, Known: store.Source{Commit: "one", Digest: u.Digest}}
	}
	l := &look{Found: &Found{Commit: "two", records: records}, in: Input{"two", files, model, loadExample}, model: model,
		former:   func(context.Context, string) (*input.Model, error) { return before, nil },
		resolved: func(files fs.FS, u *plan.Unit) *addon.Run { return resolved(files, model, u.Run) }}
	if err := l.choose(only); err != nil {
		t.Fatal(err)
	}
	for _, u := range l.units {
		u.real = &build.Real{Answer: "present"}
	}
	for _, v := range values {
		kind, path, _ := strings.Cut(v.At, ".")
		for _, id := range v.Units {
			i := slices.IndexFunc(l.units, func(u *unit) bool { return u.ID == id })
			if i < 0 {
				t.Fatalf("there is no unit %s", id)
			}
			u := l.units[i]
			o := u.Object
			for id := range u.Input {
				if strings.HasPrefix(id, kind+"/") {
					o = plan.Object(model, id)
				}
			}
			u.real.Values = append(u.real.Values, build.RealValue{Object: o, Path: path, Value: v.of(t, o.Get(path))})
		}
	}
	return l
}

// of gives the real value for a declared one.
func (v real) of(t *testing.T, declared any) any {
	if v.List == nil {
		return whole64(v.Value)
	}
	old, _ := declared.([]any)
	var now []any
	for _, one := range slices.Backward(old) { // a product has another order, which means nothing
		is := func(key string) bool { _, ok := yamltext.Lookup([]any{one}, key); return ok }
		for key, value := range v.List.Set {
			if is(key) {
				one = whole64(value)
			}
		}
		if !slices.ContainsFunc(v.List.Drop, is) {
			now = append(now, one)
		}
	}
	if len(now) != len(old)-len(v.List.Drop) {
		t.Fatalf("%s has no such entry", v.At)
	}
	return append(now, whole64(v.List.Add).([]any)...)
}

// whole64 gives numbers as a module gives them.
func whole64(value any) any {
	switch v := value.(type) {
	case int:
		return int64(v)
	case []any:
		all := []any{}
		for _, one := range v {
			all = append(all, whole64(one))
		}
		return all
	case map[string]any:
		all := in{}
		for name, one := range v {
			all[name] = whole64(one)
		}
		return all
	}
	return value
}

// Proves: CAPTURE-2, CAPTURE-3, CAPTURE-4, CAPTURE-7, CAPTURE-9, CAPTURE-10
func TestTheExamplePlatform(t *testing.T) {
	data, err := os.ReadFile("testdata/example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cases []example
	if err := yaml.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			c.run(t)
		})
	}
}

func (c *example) run(t *testing.T) {
	built := edited(t, os.DirFS("../../examples/cloud-platform"), "input-files/", c.Edits)
	before, err := loadExample(built)
	if err != nil {
		t.Fatal(everything(err))
	}
	files := edited(t, built, "input-files/", c.ByHand)
	if c.Git != nil {
		files = edited(t, handedOver(t, files, before), "gitops-repos/", c.Git)
	}
	l := looked(t, before, files, c.Only, c.Real)
	if l.files = files; c.Git != nil {
		for _, u := range l.units {
			if u.Run != nil {
				l.fromGit(u)
			}
		}
	}
	found, err := l.judge(t.Context())
	if c.Refused != "" {
		if fail.Code(err) != "capture.invalid" || !strings.Contains(everything(err), c.Refused) || found == nil || len(found.Values) != 1 {
			t.Errorf("it gives %s", everything(err))
		}
		return
	}
	if err != nil {
		t.Fatal(everything(err))
	}

	now, err := with(files, found.changes)
	if err != nil {
		t.Fatal(err)
	}
	model, err := loadExample(now)
	if err != nil {
		t.Fatal(everything(err))
	}
	after, err := plan.Make(model, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range after.Units { // what the records get
		i := slices.IndexFunc(l.units, func(one *unit) bool { return one.ID == u.ID })
		if i >= 0 && !slices.Equal(l.units[i].Needs, u.Needs) || l.digests[u.ID] != u.Digest {
			t.Errorf("the record of %s gets the needs of another input", u.ID)
		}
	}

	changes := map[string]string{}
	for _, one := range found.changes {
		old, _ := fs.ReadFile(files, one.Path)
		changes[strings.TrimPrefix(one.Path, "input-files/")] = changedLines(t, string(old), string(one.Data))
	}
	for file := range changes {
		if want := strings.TrimSpace(c.Changes[file]); changes[file] != want {
			t.Errorf("%s changes as\n%s\nand not as\n%s", file, changes[file], want)
		}
	}
	for file := range c.Changes {
		if _, ok := changes[file]; !ok {
			t.Errorf("%s does not change", file)
		}
	}
	for _, v := range found.Values {
		if data, err := fs.ReadFile(files, v.File); err != nil || v.Line < 1 || v.Line > strings.Count(string(data), "\n") {
			t.Errorf("%s %s stands in %s:%d", v.Object, v.Path, v.File, v.Line)
		}
	}

	left := map[string][]string{}
	for _, one := range found.Left {
		left[one.Why] = append(left[one.Why], one.Object+" "+one.Path)
	}
	if !maps.EqualFunc(left, c.Left, slices.Equal) {
		t.Errorf("it leaves %q, not %q", left, c.Left)
	}
	if differs := len(changes)+len(c.Edited)+len(left) > 0; found.Differs() != differs || found.Writes() != (len(changes)+len(c.Edited) > 0) {
		t.Errorf("differs: %v, writes: %v", found.Differs(), found.Writes())
	}
	proved := map[string]bool{}
	for _, one := range found.Edited {
		proved[one.Unit+" "+one.Path] = one.Proved
	}
	if !maps.Equal(proved, c.Edited) {
		t.Errorf("changed by hand is %v, not %v", proved, c.Edited)
	}
	for _, want := range c.NotChecked {
		if id, path, _ := strings.Cut(want, " "); !slices.Contains(found.NotChecked, Field{id, path}) {
			t.Errorf("nothing says that %s was not checked", want)
		}
	}
	for _, one := range found.NotChecked {
		for _, v := range c.Real {
			if kind, path, _ := strings.Cut(v.At, "."); strings.HasPrefix(one.Object, kind+"/") && len(v.Units) == 1 && one.Object == v.Units[0] && covers([]string{path}, one.Path) != none {
				t.Errorf("%s %s was read, and counts as not checked", one.Object, one.Path)
			}
		}
	}

	if !c.Alone {
		return
	}
	for _, v := range c.Real {
		if len(v.Units) > 1 {
			continue
		}
		l := looked(t, before, files, v.Units, []real{v})
		digests := maps.Clone(l.digests)
		if _, err := l.judge(t.Context()); err != nil {
			t.Errorf("%s alone: %s", v.At, everything(err))
		}
		for id := range digests {
			if l.digests[id] != digests[id] && id != v.Units[0] {
				t.Errorf("%s of %s changes %s too", v.At, v.Units[0], id)
			}
		}
	}
}

// changedLines compares two texts as `git diff` does, without the lines that stay.
func changedLines(t *testing.T, old, now string) string {
	t.Helper()
	folder := t.TempDir()
	for name, text := range map[string]string{"old": old, "now": now} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var kept []string
	for _, line := range strings.Split(buildtest.Git(t, folder, "diff", "--no-index", "--unified=0", "old", "now"), "\n")[4:] {
		if !strings.HasPrefix(line, "@@") {
			kept = append(kept, line)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}
