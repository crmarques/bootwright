package providers

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/workspace"
	"github.com/crmarques/bootwright/internal/yamlformat"
)

// Proves: ARCHITECTURE-10, GIT-37
func TestGitURLGolden(t *testing.T) {
	var out strings.Builder
	for _, base := range []string{"https://git.example.test", "https://git.example.test/", "https://git.example.test:8443", "https://git.example.test/team/", "https://GIT.Example.test"} {
		for _, project := range []string{"grp/proj", "grp/proj.git", "Grp/Proj", "Grp/Proj.GIT", "grp/sub/proj.git", "grp/proj.git.git"} {
			repo := &api.GitRepositorySpec{Project: project, Branch: "release/1"}
			a, err := gitAccess{base: base}.project(repo)
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&out, "== base=%q project=%q\nreader=%s writer=%s branch=%s receipt=%s\n", base, project, a.reader.URL, a.writer.URL, a.reader.Branch, workspace.PublicationReceiptName(a.reader.URL, repo.Branch))
			route := routeAccess{mark: "mark"}
			route.access = a
			d := gitRoute{namespace: "openshift-gitops", target: "hub-east", publication: publication{name: "management", repo: repo}}
			data, err := yamlformat.Marshal(d.root(route))
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&out, "%s", data)
		}
	}
	got := out.String()
	path := filepath.Join("testdata", "git-url.golden")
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
