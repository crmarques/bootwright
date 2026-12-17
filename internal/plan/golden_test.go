package plan

import (
	"cmp"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
)

// update rewrites every golden of this package instead of comparing it:
// ./scripts/go test -count=1 ./internal/plan/ -run Golden -update
var update = flag.Bool("update", false, "rewrite testdata/*.golden from the current output")

func readGolden(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	return string(data)
}

// matchesGolden compares text with testdata/<name>. A golden never holds a
// blank last line or a trailing space, which git diff --check refuses.
func matchesGolden(t *testing.T, name, text string) {
	t.Helper()
	if text == "" || !strings.HasSuffix(text, "\n") || strings.HasSuffix(text, "\n\n") {
		t.Fatalf("%s: the text must end in exactly one newline", name)
	}
	for number, line := range strings.Split(text, "\n") {
		if strings.TrimRight(line, " \t") != line {
			t.Fatalf("%s: line %d ends in a space or tab", name, number+1)
		}
	}
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if want := readGolden(t, name); want != text {
		t.Errorf("%s differs (-golden +got); rerun with -update if the change is intended:\n%s", path, lineDiff(want, text))
	}
}

// lineDiff lists the lines only the golden holds (-) and only the output holds
// (+), each numbered in its own text, along a longest common subsequence.
func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	common := make([][]int, len(w)+1)
	for i := range common {
		common[i] = make([]int, len(g)+1)
	}
	for i := len(w) - 1; i >= 0; i-- {
		for j := len(g) - 1; j >= 0; j-- {
			if w[i] == g[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var out strings.Builder
	shown := 0
	for i, j := 0, 0; i < len(w) || j < len(g); {
		switch {
		case i < len(w) && j < len(g) && w[i] == g[j]:
			i, j = i+1, j+1
			continue
		case i < len(w) && (j == len(g) || common[i+1][j] >= common[i][j+1]):
			fmt.Fprintf(&out, "-%d: %s\n", i+1, w[i])
			i++
		default:
			fmt.Fprintf(&out, "+%d: %s\n", j+1, g[j])
			j++
		}
		if shown++; shown == 60 {
			out.WriteString("... more differences\n")
			break
		}
	}
	return out.String()
}

type goldenSource struct {
	name    string
	fixture bool
	files   []desiredstate.SourceFile
}

func resolveSource(t *testing.T, files []desiredstate.SourceFile) *blueprint.Admission {
	t.Helper()
	packages, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files, packages)
	if err != nil {
		t.Fatalf("%#v", err)
	}
	return b
}

func readSource(t *testing.T, dir string) []desiredstate.SourceFile {
	t.Helper()
	src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return src.Files
}

// goldenSources lists every blueprint a golden covers: each tracked example
// (examples/*/input-files, plus the metro-dr blueprint its script assembles)
// and each synthetic fixture under testdata/fixtures. The examples/wip tree is
// untracked and never read.
func goldenSources(t *testing.T) []goldenSource {
	t.Helper()
	var sources []goldenSource
	examples, err := filepath.Glob("../../examples/*/input-files")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range examples {
		name := filepath.Base(filepath.Dir(dir))
		if name == "wip" {
			continue
		}
		sources = append(sources, goldenSource{name: "example-" + name, files: readSource(t, dir)})
	}
	assembled := filepath.Join(t.TempDir(), "input")
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "../../examples/metro-dr/assemble.py", assembled, "--policy", "--protect", "--passive")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	sources = append(sources, goldenSource{name: "example-metro-dr", files: readSource(t, assembled)})
	fixtures, err := filepath.Glob("testdata/fixtures/*")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range fixtures {
		sources = append(sources, goldenSource{name: "fixture-" + filepath.Base(dir), fixture: true, files: readSource(t, dir)})
	}
	return sources
}

// identityText prints one line per value for each step, sorted by step id, so
// a changed value reads as one self-contained line: "<step> | <field> | <value>".
// Needs are sorted and one per line, so that a changed edge is one line too.
func identityText(p *Plan, keep func(Step) bool) string {
	steps := slices.Clone(p.Steps)
	slices.SortFunc(steps, func(a, b Step) int { return strings.Compare(a.ID, b.ID) })
	var out strings.Builder
	line := func(id, field, value string) {
		fmt.Fprintf(&out, "%s | %s | %s\n", id, field, cmp.Or(value, "-"))
	}
	for _, s := range steps {
		if keep != nil && !keep(s) {
			continue
		}
		line(s.ID, "action", s.Action)
		line(s.ID, "request", s.Request)
		line(s.ID, "immutable", s.Immutable)
		line(s.ID, "initial", s.Initial)
		needs := slices.Clone(s.Needs)
		slices.Sort(needs)
		if len(needs) == 0 {
			line(s.ID, "needs", "")
		}
		for _, need := range needs {
			line(s.ID, "needs", need)
		}
	}
	return out.String()
}

func mustBuild(t *testing.T, b *blueprint.Admission) *Plan {
	t.Helper()
	p, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Proves: PLAN-9
//
// The identity of every planned step is pinned for each tracked example and
// each synthetic fixture. A moved default, a changed request or immutable
// input, a different first-install input or a new dependency edge changes
// one line of a golden. Regenerate with the -update flag above.
func TestPlanIdentityGolden(t *testing.T) {
	sources := goldenSources(t)
	names := map[string]bool{}
	for _, source := range sources {
		names[source.name] = true
		t.Run(source.name, func(t *testing.T) {
			matchesGolden(t, "plan-"+source.name+".golden", identityText(mustBuild(t, resolveSource(t, source.files)), nil))
		})
	}
	stale, err := filepath.Glob("testdata/plan-*.golden")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range stale {
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "plan-"), ".golden")
		if !names[name] {
			t.Errorf("%s has no blueprint; delete it", path)
		}
	}
}

// Every arm of MachineProvider and of the Machine OS mode has a synthetic
// fixture that selects it, so a new arm cannot ship without a golden.
func TestFixturesCoverEveryArm(t *testing.T) {
	used := map[string]bool{}
	for _, source := range goldenSources(t) {
		if !source.fixture {
			continue
		}
		for _, o := range resolveSource(t, source.files).Objects {
			var spec reflect.Value
			switch s := o.Spec.(type) {
			case *api.MachineProviderSpec:
				spec = reflect.ValueOf(s).Elem()
			case *api.MachineSpec:
				spec = reflect.ValueOf(&s.OS).Elem()
			default:
				continue
			}
			for i := range spec.NumField() {
				if spec.Type().Field(i).Tag.Get("arm") == "true" && !spec.Field(i).IsNil() {
					used[spec.Type().Name()+"."+spec.Type().Field(i).Name] = true
				}
			}
		}
	}
	for _, typ := range []reflect.Type{reflect.TypeFor[api.MachineProviderSpec](), reflect.TypeFor[api.MachineOS]()} {
		for i := range typ.NumField() {
			if key := typ.Name() + "." + typ.Field(i).Name; typ.Field(i).Tag.Get("arm") == "true" && !used[key] {
				t.Errorf("no fixture under testdata/fixtures selects %s", key)
			}
		}
	}
}

// A CephCluster that omits vendor.callHome takes the admission default
// "disabled", which its immutable identity and request both carry. The
// tracked example sets callHome: enabled, so only this variant pins the default.
func TestCephWithoutCallHomeGolden(t *testing.T) {
	files := readSource(t, "../../examples/cloud-platform/input-files")
	const path = "clusters/ceph-stretch/cluster.yaml"
	for i, f := range files {
		if f.Path() != path {
			continue
		}
		text := string(f.Bytes())
		if strings.Count(text, "\n    callHome: enabled\n") != 1 {
			t.Fatal("the example no longer sets callHome once")
		}
		files[i] = desiredstate.NewSourceFile(path, []byte(strings.Replace(text, "\n    callHome: enabled\n", "\n", 1)))
	}
	b := resolveSource(t, files)
	for _, o := range b.Objects {
		if spec, ok := o.Spec.(*api.CephClusterSpec); ok && spec.Vendor.CallHome != "disabled" {
			t.Fatalf("%s callHome = %q, want the admission default", o.Identity(), spec.Vendor.CallHome)
		}
	}
	p, err := Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "ceph-without-callhome.golden", identityText(p, func(s Step) bool { return strings.HasPrefix(s.Object, "CephCluster/") }))
}

// Proves: PLAN-9
//
// Contract rows decide which actions a stored plan may carry and which steps a
// destroy may remove. Dropping or adding an action, or changing one column of a
// row, changes one golden line.
func TestContractGolden(t *testing.T) {
	var out strings.Builder
	line := func(kind api.Kind, field, value string) {
		fmt.Fprintf(&out, "%s | %s | %s\n", kind, field, cmp.Or(value, "-"))
	}
	for _, kind := range api.Kinds() {
		c, ok := Contract(kind)
		if !ok {
			line(kind, "contract", "none")
			continue
		}
		line(kind, "actions", c.Actions)
		line(kind, "create", c.Create)
		line(kind, "observe", c.Observe)
		line(kind, "update", c.Update.String())
		line(kind, "replace", c.Replace.String())
		line(kind, "recover", c.Recover)
		line(kind, "remove", c.Remove.String())
		line(kind, "data-loss", fmt.Sprint(c.DataLoss))
		line(kind, "recovery", c.Recovery.String())
		line(kind, "pinned", c.Pinned)
		line(kind, "settable", c.Settable)
		for _, action := range strings.Fields(c.Actions) {
			result := "removable"
			if err := (Step{Object: string(kind) + "/x", Action: action}).CheckRemoval(); err != nil {
				result = err.Error()
			}
			line(kind, "removal "+action, result)
		}
	}
	matchesGolden(t, "contract.golden", out.String())
}
