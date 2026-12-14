package workspace

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"github.com/crmarques/bootwright/internal/engine"
	"io"
	"os"
	"testing"
)

func TestRendererSelection(t *testing.T) {
	s := Store{Root: t.TempDir()}
	add := func(version, reported string) {
		t.Helper()
		_, err := s.AddArtifact(t.Context(), "helm-"+version, "fixture", "", func(w io.Writer) error {
			z := gzip.NewWriter(w)
			a := tar.NewWriter(z)
			data := "#!/bin/sh\necho v" + reported + "+g1234\n"
			if err := a.WriteHeader(&tar.Header{Name: "linux-amd64/helm", Mode: 0755, Size: int64(len(data))}); err != nil {
				return err
			}
			if _, err := io.WriteString(a, data); err != nil {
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
	versions := map[string]string{"virtctl": DefaultVirtctlVersion}
	for name, policy := range rendererPolicy {
		versions[name] = policy.preferred
	}
	for name, want := range versions {
		var version string
		if json.Unmarshal(manifest.Offline.Controller[name], &version) != nil || version != want {
			t.Fatalf("stale tool version for %s", name)
		}
	}
}
