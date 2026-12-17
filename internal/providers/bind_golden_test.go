package providers

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/workspace"
)

// update rewrites testdata/bind.golden instead of comparing it:
// ./scripts/go test ./internal/providers -run TestBindGolden -update
var update = flag.Bool("update", false, "rewrite testdata/bind.golden from the current output")

// fullRunner offers every capability a controller host can have, and runs none.
type fullRunner struct{}

var (
	_ remoteRunner    = fullRunner{}
	_ cephRetirer     = fullRunner{}
	_ cephRunner      = fullRunner{}
	_ preparingRunner = fullRunner{}
	_ packageRunner   = fullRunner{}
)

func (fullRunner) Local(context.Context, string, any) ([]byte, error) { return nil, nil }
func (fullRunner) Remote(context.Context, runner.SSH, string, any) ([]byte, error) {
	return nil, nil
}
func (fullRunner) CephRetire(context.Context, runner.SSH, map[string]any) (string, error) {
	return "", nil
}
func (fullRunner) CephDaemons(context.Context, runner.SSH, string) ([]byte, error) {
	return nil, nil
}
func (fullRunner) Prepared(context.Context, string, any, func([]byte) error) ([]byte, error) {
	return nil, nil
}
func (fullRunner) Package(context.Context, runner.PackageJob) (map[string][]byte, error) {
	return nil, nil
}

// trackedExample reads only the files Git tracks, so a scratch file in the
// working tree can never change the golden.
func trackedExample(t *testing.T, name string) []desiredstate.SourceFile {
	t.Helper()
	files := trackedTree(t, "examples/"+name+"/input-files/")
	if len(files) == 0 {
		t.Fatalf("no tracked input files for example %s", name)
	}
	return files
}

func trackedTree(t *testing.T, prefix string) []desiredstate.SourceFile {
	t.Helper()
	root := filepath.Join("..", "..")
	out, err := exec.Command("git", "-C", root, "ls-files", "-z", "--", prefix).Output()
	if err != nil {
		t.Fatal(err)
	}
	var files []desiredstate.SourceFile
	for _, path := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if path == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, desiredstate.NewSourceFile(strings.TrimPrefix(path, prefix), data))
	}
	return files
}

type boundExample struct {
	b      *blueprint.Admission
	op     *engine.Operation
	bound  map[string]engine.Driver
	active workspace.Context
	store  workspace.Store
}

type exampleEdit struct {
	beforePlan func(*blueprint.Admission)
	afterPlan  func(*blueprint.Admission, *plan.Plan)
}

func bindExample(t *testing.T, name string, local services.LocalRunner, edit exampleEdit) boundExample {
	t.Helper()
	files := trackedExample(t, name)
	packages, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files, packages)
	if err != nil {
		t.Fatal(err)
	}
	if edit.beforePlan != nil {
		edit.beforePlan(b)
	}
	p, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if edit.afterPlan != nil {
		edit.afterPlan(b, p)
	}
	commits := map[string]string{"blueprint": strings.Repeat("0", 40)}
	trees := map[string][]desiredstate.SourceFile{}
	for _, o := range b.Objects {
		if _, ok := o.Spec.(*api.GitRepositorySpec); ok {
			if tree := trackedTree(t, "examples/"+name+"/gitops-repos/"+o.Metadata.Name+"/"); len(tree) > 0 {
				commits[o.Metadata.Name], trees[o.Metadata.Name] = strings.Repeat("a", 40), tree
			}
		}
	}
	read := func(repo, _ string) ([]desiredstate.SourceFile, error) { return trees[repo], nil }
	if err = p.PinContent(b, commits, read, func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(t.Context(), "golden", files)
	if err != nil {
		t.Fatal(err)
	}
	op := &engine.Operation{Command: "apply", ID: "op-golden", Plan: p}
	bound, err := Bind(t.Context(), store, active, b, op, local, false)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return boundExample{b: b, op: op, bound: bound, active: active, store: store}
}

func TestBindGolden(t *testing.T) {
	var text strings.Builder
	for _, name := range []string{"blank-vm", "cloud-platform", "libvirt-lab", "standalone"} {
		e := bindExample(t, name, fullRunner{}, exampleEdit{})
		fmt.Fprintf(&text, "# %s\n", name)
		var unbound []string
		for _, s := range e.op.Plan.Steps {
			d, ok := e.bound[s.ID]
			if !ok {
				unbound = append(unbound, s.ID)
				continue
			}
			fmt.Fprintf(&text, "%s\t%T\n", s.ID, d)
		}
		for id := range e.bound {
			if !slices.ContainsFunc(e.op.Plan.Steps, func(s plan.Step) bool { return s.ID == id }) {
				t.Errorf("%s: driver %s has no plan step", name, id)
			}
		}
		fmt.Fprintf(&text, "unbound\n")
		for _, id := range unbound {
			fmt.Fprintf(&text, "%s\n", id)
		}
	}
	got := text.String()
	path := filepath.Join("testdata", "bind.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != got {
		t.Errorf("driver binding changed; rerun with -update if intended\n--- golden\n%s\n--- got\n%s", want, got)
	}
}
