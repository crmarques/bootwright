package delivery

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
)

func TestApplications(t *testing.T) {
	root := "../../examples/cloud-platform"
	files, err := (inputfs.Reader{}).ReadDirectory(t.Context(), root+"/input-files")
	if err != nil {
		t.Fatal(err)
	}
	packages, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files.Files, packages)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := Applications(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 48 {
		t.Fatalf("generated %d entries", len(entries))
	}
	for _, app := range entries {
		file := filepath.Join(root, "gitops-repos", app.Repository, app.Path)
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		prepared, err := app.YAML()
		if err != nil {
			t.Fatal(err)
		}
		if err = app.Check(data); err != nil {
			t.Errorf("%s: %v\n%s", file, err, prepared)
		}
		if !bytes.Equal(prepared, data) {
			t.Errorf("%s does not match the generated first values", file)
		}
		for _, bad := range [][]byte{
			bytes.Replace(data, []byte("https://"), []byte("https://other.example.test/"), 1),
			append(bytes.Clone(data), []byte("---\nkind: Secret\n")...),
			append(bytes.Clone(data), []byte("  sources:\n    - repoURL: https://other.example.test\n")...),
		} {
			if app.Check(bad) == nil {
				t.Fatal("accepted an unauthorized route", file)
			}
		}
		if err = app.Check(bytes.Replace(data, []byte("prune: false"), []byte("prune: true"), 1)); err != nil {
			t.Fatal("Git-owned policy rejected", file)
		}
	}
	if entries.CheckPaths("management", IndexLayer(map[string][]byte{"argocd/clusters/hub-east/unknown.yaml": nil})) == nil {
		t.Fatal("unbound application accepted")
	}
}
