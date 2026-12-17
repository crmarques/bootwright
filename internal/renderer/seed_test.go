package renderer

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/nativegate"
)

// Render the actual first values of every packaged Kubernetes step. Only
// the shipped fixtures may run through external renderers in this test.
func TestCloudSeeds(t *testing.T) {
	source, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), source.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, binding := range b.Bindings {
		run := b.Runs[binding.ID()]
		for _, step := range run.Package.Flow {
			if step.K8s == nil || step.K8s.Source == "repository" {
				continue
			}
			count++
			t.Run(binding.ID()+"/"+step.Name, func(t *testing.T) {
				var candidate delivery.Candidate
				var err error
				const ca = "synthetic-engine-only-bundle"
				if step.K8s.ApplyBy == "bootwright" {
					candidate, err = delivery.PrepareEngine(b, binding, step, func(string) ([]byte, error) { return []byte(ca), nil })
				} else {
					candidate, err = delivery.Prepare(b, binding, step)
				}
				if err != nil {
					t.Fatal(err)
				}
				admin := true
				manifests, err := Render(t.Context(), candidate, Profile{Access: api.ProjectAccess{Admin: &admin}, Helm: "/usr/bin/helm", Kustomize: "/usr/bin/kustomize", Release: "release", Version: "1.35.0", APIs: []string{"v1"}})
				if err != nil || len(manifests) == 0 {
					t.Fatal("runtime render", err)
				}
				root := t.TempDir()
				for path, data := range candidate.Files {
					if step.K8s.ApplyBy != "bootwright" && bytes.Contains(data, []byte(ca)) {
						t.Fatal("private data reached candidate")
					}
					f := filepath.Join(root, path)
					if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(f, data, 0600); err != nil {
						t.Fatal(err)
					}
				}
				render := func(program string, args ...string) []byte {
					path, err := exec.LookPath(program)
					if err != nil {
						nativegate.Missing(t, program)
					}
					cmd := exec.CommandContext(t.Context(), path, args...)
					cmd.Dir = filepath.Join(root, candidate.Path)
					cmd.Env = []string{"HOME=" + root, "PATH=/usr/bin:/bin"}
					out, err := cmd.CombinedOutput()
					if err != nil {
						t.Fatalf("%s %v: %v %s", program, args, err, out)
					}
					return out
				}
				var out []byte
				if candidate.Renderer == "helm" {
					render("helm", "dependency", "build", "--skip-refresh", ".")
					out = render("helm", "template", "release", ".")
				} else {
					out = render("kustomize", "build", ".")
				}
				if !bytes.Contains(out, []byte("kind:")) || bytes.Contains(out, []byte("from-inputs")) || bytes.Contains(out, []byte("name: inputs\n")) {
					t.Fatal("incomplete render")
				}
			})
		}
	}
	if count == 0 {
		t.Fatal("empty delivery plan")
	}
	t.Logf("rendered %d steps", count)
}
