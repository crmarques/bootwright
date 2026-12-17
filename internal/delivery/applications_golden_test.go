package delivery

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
)

func admitExample(t *testing.T, name string) *blueprint.Admission {
	t.Helper()
	files, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/"+name+"/input-files")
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
	return b
}

// Proves: ARCHITECTURE-10, GIT-37
// Proves: COMPATIBILITY-7
func TestApplicationsGolden(t *testing.T) {
	var out strings.Builder
	for _, name := range []string{"blank-vm", "cloud-platform", "libvirt-lab", "standalone"} {
		entries, err := Applications(admitExample(t, name))
		fmt.Fprintf(&out, "== example %s entries=%d err=%v\n", name, len(entries), err)
		keys := make([]string, 0, len(entries))
		for key := range entries {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			e := entries[key]
			data, err := e.YAML()
			fmt.Fprintf(&out, "-- %s repository=%s path=%s err=%v\n%s", key, e.Repository, e.Path, err, data)
		}
	}
	for _, base := range []string{"https://git.example.test", "https://git.example.test/", "https://git.example.test:8443", "https://git.example.test:8443/", "https://git.example.test/team/", "https://GIT.Example.test"} {
		for _, project := range []string{"grp/proj", "grp/proj.git", "Grp/Proj", "Grp/Proj.GIT", "grp/sub/proj.git", "grp/proj.git.git", "grp/proj.gitx"} {
			b := admitExample(t, "cloud-platform")
			for _, o := range b.Objects {
				switch spec := o.Spec.(type) {
				case *api.GitServerSpec:
					if spec.Managed != nil {
						spec.Managed.URL = base
					} else {
						spec.External.URL = base
					}
				case *api.GitRepositorySpec:
					spec.Project = project
				}
			}
			entries, err := Applications(b)
			if err != nil {
				t.Fatal(err)
			}
			urls := map[string]bool{}
			for _, e := range entries {
				data, err := e.YAML()
				if err != nil {
					t.Fatal(err)
				}
				for line := range strings.SplitSeq(string(data), "\n") {
					if strings.Contains(line, "repoURL:") {
						urls[strings.TrimSpace(line)] = true
					}
				}
			}
			found := make([]string, 0, len(urls))
			for line := range urls {
				found = append(found, line)
			}
			slices.Sort(found)
			fmt.Fprintf(&out, "== edge base=%q project=%q\n%s\n", base, project, strings.Join(found, "\n"))
		}
	}
	got := out.String()
	if !strings.Contains(got, "kind: Application") || !strings.Contains(got, "argocd/clusters/") {
		t.Fatal("no Application was produced")
	}
	path := filepath.Join("testdata", "applications.golden")
	if *update {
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
		t.Errorf("%s differs; rerun with -update if the change is intended", path)
	}
}
