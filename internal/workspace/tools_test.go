package workspace

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
)

var fixtureTool = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "bootwright-renderer-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "renderer")
	cmd := exec.Command("../../scripts/go", "build", "-ldflags=-s -w", "-o", file, "testdata/renderer.go")
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, out)
	}
	return os.ReadFile(file)
})

func rendererBinary(t *testing.T, version string) []byte {
	t.Helper()
	b, err := fixtureTool()
	if err != nil {
		t.Fatal(err)
	}
	return append(b[:len(b):len(b)], fmt.Sprintf("%32s", "v"+version+"+g1234")...)
}

func addRenderer(t *testing.T, s Store, tool, version, reported string) {
	member := tool
	if tool == "helm" {
		member = "linux-amd64/helm"
	}
	t.Helper()
	_, err := s.AddArtifact(t.Context(), tool+"-"+version, "fixture", "", func(w io.Writer) error {
		z := gzip.NewWriter(w)
		a := tar.NewWriter(z)
		data := rendererBinary(t, reported)
		if err := a.WriteHeader(&tar.Header{Name: member, Mode: 0755, Size: int64(len(data))}); err != nil {
			return err
		}
		if _, err := a.Write(data); err != nil {
			return err
		}
		if err := a.Close(); err != nil {
			return err
		}
		return z.Close()
	}, func(Artifact) (bool, error) { return true, nil })
	if err != nil {
		t.Fatal(err)
	}
}

// Proves: CONTROLLER-19, CONTROLLER-20, CONTROLLER-23, ENVIRONMENT-15, ENVIRONMENT-16
func TestRendererFamiliesAndPins(t *testing.T) {
	s := Store{Root: t.TempDir()}
	selectVersion := func(tool, selector, want string, prior engine.ToolPin) engine.ToolPin {
		t.Helper()
		_, pin, err := s.Renderer(t.Context(), tool, selector, prior, nil)
		if err != nil || pin.Version != want || pin.SHA256 == "" || pin.ArtifactSHA256 == "" {
			t.Fatalf("%s %q got %+v: %v", tool, selector, pin, err)
		}
		return pin
	}
	addRenderer(t, s, "kustomize", "5.8", "5.8.3")
	prior := selectVersion("kustomize", "", "5.8.3", engine.ToolPin{})
	if prior.Artifact != "kustomize-5.8" {
		t.Fatal(prior)
	}
	addRenderer(t, s, "kustomize", "5.8.9", "5.8.9")
	addRenderer(t, s, "kustomize", "5.8.10", "5.8.10")
	addRenderer(t, s, "kustomize", "5.9.0", "5.9.0")
	for _, selector := range []string{"", "5", "5.8"} {
		selectVersion("kustomize", selector, "5.8.10", engine.ToolPin{})
	}
	selectVersion("kustomize", "5.8.9", "5.8.9", engine.ToolPin{})
	if next := selectVersion("kustomize", "5.8", "5.8.3", prior); next != prior {
		t.Fatal(next)
	}
	if _, _, err := s.Renderer(t.Context(), "kustomize", "5.8.3", engine.ToolPin{}, nil); err == nil {
		t.Fatal("exact override accepted a partial artifact name")
	}
	addRenderer(t, s, "helm", "4", "4.3.3")
	selectVersion("helm", "4", "4.3.3", engine.ToolPin{})
	addRenderer(t, s, "helm", "4.2.9", "4.2.9")
	addRenderer(t, s, "helm", "4.3.3", "4.3.3")
	selectVersion("helm", "4.2", "4.2.9", engine.ToolPin{})
	selected := selectVersion("helm", "4", "4.3.3", engine.ToolPin{})
	if _, _, err := s.Renderer(t.Context(), "helm", "4", engine.ToolPin{}, []string{selected.ArtifactSHA256}); err == nil {
		t.Fatal("revoked selection downgraded")
	}
	addRenderer(t, s, "helm", "4.3.4", "4.3.2")
	if _, _, err := s.Renderer(t.Context(), "helm", "4", engine.ToolPin{}, nil); err == nil {
		t.Fatal("invalid winner downgraded")
	}
	addRenderer(t, s, "helm", "3.20", "3.19.1")
	if _, _, err := s.Renderer(t.Context(), "helm", "3.20", engine.ToolPin{}, nil); err == nil {
		t.Fatal("accepted wrong minor")
	}
}

func TestRendererSelection(t *testing.T) {
	s := Store{Root: t.TempDir()}
	add := func(version, reported string) { addRenderer(t, s, "helm", version, reported) }
	for _, v := range []string{"3.17.1", "3.16.1", "3.17.2", "4.9.1"} {
		if v != "3.17.1" {
			add(v, "3.17.3")
		}
		if _, _, err := s.Renderer(t.Context(), "helm", v, engine.ToolPin{}, nil); err == nil {
			t.Fatalf("accepted missing, unsupported or mismatched %s", v)
		}
	}
	add("3.17.1", "3.17.1")
	path, pin, err := s.Renderer(t.Context(), "helm", "3.17.1", engine.ToolPin{}, nil)
	if err != nil || pin.Version != "3.17.1" || len(pin.SHA256) != 64 || len(pin.ArtifactSHA256) != 64 {
		t.Fatalf("%+v %v", pin, err)
	}
	if _, next, err := s.Renderer(t.Context(), "helm", "", pin, nil); err != nil || next != pin {
		t.Fatal("lost pin", err)
	}
	for _, sum := range []string{pin.SHA256, pin.ArtifactSHA256} {
		if _, _, err := s.Renderer(t.Context(), "helm", "", pin, []string{sum}); err == nil {
			t.Fatal("revoked pin")
		}
	}
	if err = os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("changed"), 0500); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0500); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Renderer(t.Context(), "helm", "", pin, nil); err == nil {
		t.Fatal("cache tampering accepted")
	}
}

func TestQualificationToolVersions(t *testing.T) {
	raw, err := os.ReadFile("../../qualification.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Offline struct {
			Controller map[string]json.RawMessage `json:"controller"`
		} `json:"offline-tested"`
	}
	if err = json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	versions := map[string]string{"virtctl": clientTools["virtctl"].defaultVersion}
	for name := range rendererPolicy {
		versions[name] = preferredRenderer(name)
	}
	for name, want := range versions {
		var version string
		if json.Unmarshal(manifest.Offline.Controller[name], &version) != nil || version != want {
			t.Fatalf("stale tool version for %s", name)
		}
	}
}
