package delivery

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
)

var update = flag.Bool("update", false, "rewrite testdata/*.golden from the current output")

// Proves: COMPATIBILITY-7
func TestSeedMetadataGolden(t *testing.T) {
	files, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, binding := range b.Bindings {
		run := b.Runs[binding.ID()]
		for _, step := range run.Package.Flow {
			if step.K8s == nil {
				continue
			}
			c, err := Prepare(b, binding, step)
			fmt.Fprintf(&out, "== %s %s path=%s renderer=%s pending=%t\n", binding.ID(), step.Name, c.Path, c.Renderer, err != nil)
			names := make([]string, 0, len(c.Files))
			for name := range c.Files {
				names = append(names, name)
			}
			slices.Sort(names)
			for _, name := range names {
				if strings.HasSuffix(name, "/metadata.yaml") {
					fmt.Fprintf(&out, "-- %s\n%s", name, c.Files[name])
				} else {
					fmt.Fprintf(&out, "-- %s\n", name)
				}
			}
		}
	}
	got := out.String()
	if !strings.Contains(got, "kind: AddonContent") {
		t.Fatal("no seed metadata was produced")
	}
	path := filepath.Join("testdata", "seed-metadata.golden")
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
		t.Errorf("%s differs; rerun with -update if the change is intended\n--- golden\n%s\n--- got\n%s", path, want, got)
	}
}

// Proves: COMPATIBILITY-7
func TestDetectRenderer(t *testing.T) {
	for _, c := range []struct {
		files     []string
		fallback  Renderer
		want      Renderer
		ambiguous bool
	}{
		{nil, Kustomize, Kustomize, false},
		{nil, Directory, Directory, false},
		{[]string{"Chart.yaml"}, Directory, Helm, false},
		{[]string{"kustomization.yaml"}, Directory, Kustomize, false},
		{[]string{"Chart.yaml", "kustomization.yaml"}, Kustomize, Helm, true},
	} {
		got, ambiguous := DetectRenderer(func(name string) bool { return slices.Contains(c.files, name) }, c.fallback)
		if got != c.want || ambiguous != c.ambiguous {
			t.Errorf("%v with fallback %q: got %q ambiguous=%t", c.files, c.fallback, got, ambiguous)
		}
	}
}
