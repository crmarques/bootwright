package workspace

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func zipFixture(t *testing.T, names []string, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range names {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func importFixture(t *testing.T, s Store, name string, content []byte, p Packaging) (Artifact, error) {
	return s.ImportArtifact(t.Context(), name, "fixture", fmt.Sprintf("%x", sha256.Sum256(content)), p, func(w io.Writer) error { _, err := w.Write(content); return err }, func(Artifact) (bool, error) { return true, nil })
}

// Proves: TRUST-17, TRUST-18, TRUST-19, CONTROLLER-21, CONTROLLER-23
func TestToolPackaging(t *testing.T) {
	data := rendererBinary(t, "4.3.3")
	for _, format := range []string{"binary", "zip"} {
		t.Run(format, func(t *testing.T) {
			s := Store{Root: t.TempDir()}
			content := data
			if format == "zip" {
				content = zipFixture(t, []string{"bin/helm"}, data)
			}
			a, err := importFixture(t, s, "helm-4.3.3", content, Packaging{Format: "auto"})
			if err != nil || a.Format != format {
				t.Fatal(a, err)
			}
			_, pin, err := s.Renderer(t.Context(), "helm", "4.3", engine.ToolPin{}, nil)
			if err != nil || pin.Format != format || pin.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) || pin.ArtifactSHA256 != a.Digest {
				t.Fatal(pin, err)
			}
			if _, replay, err := s.Renderer(t.Context(), "helm", "", pin, nil); err != nil || replay != pin {
				t.Fatal(replay, err)
			}
		})
	}
}

// Proves: OS-59, TRUST-17, TRUST-19
func TestMediaPackaging(t *testing.T) {
	s := Store{Root: t.TempDir()}
	data := []byte("installation media")
	content := zipFixture(t, []string{"a/boot.iso", "b/boot.iso"}, data)
	add := func(member string) (Artifact, error) {
		return importFixture(t, s, "media", content, Packaging{Members: []string{member}})
	}
	for _, bad := range [][]string{{"a.iso", "b.iso"}, {"a.iso", "../other"}, {"./a.iso", "a.iso"}, {"/boot.iso"}, {"boot.iso", "C:/other"}} {
		if _, err := importFixture(t, s, "media", zipFixture(t, bad, data), Packaging{}); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := importFixture(t, s, "media", content, Packaging{Format: "binary"}); err == nil {
		t.Fatal("format mismatch")
	}
	a, err := add("a/boot.iso")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = add("a/boot.iso"); err != nil {
		t.Fatal(err)
	}
	if _, err = add("b/boot.iso"); err == nil {
		t.Fatal("changed member")
	}
	if _, _, err = s.InstallMedia("media", a.Digest); err == nil {
		t.Fatal("accepted source as ISO")
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	m, file, err := s.InstallMedia("media", sum)
	if err != nil || m.Digest != sum || m.Size != int64(len(data)) {
		t.Fatal(m, err)
	}
	driver := ArtifactDriver{Store: s, Name: "media", Expected: sum}
	obs, err := driver.Observe(t.Context(), plan.Step{}, engine.Record{})
	if err != nil || obs.Identity != sum || obs.Pin == sum || obs.Pin != m.Pin {
		t.Fatal(obs, err)
	}
	if _, err := driver.Observe(t.Context(), plan.Step{}, engine.Record{ApprovedPin: sum}); err == nil {
		t.Fatal("changed image recipe")
	}
	image := api.Object{Kind: api.MachineImage, Metadata: api.Metadata{Name: "test"}, Spec: &api.MachineImageSpec{Artifact: "media"}}
	var point Point
	point.captureMedia(s, []api.Object{image}, &engine.State{Records: map[string]engine.Record{image.Identity(): {ApprovedPin: m.Pin}}})
	if len(point.Media) != 1 || point.Media[0].Members["media"].Member != "a/boot.iso" {
		t.Fatal(point)
	}
	got, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(data, got) {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.InstallMedia("media", sum); err == nil {
		t.Fatal("corrupt media")
	}
	if got, err := driver.Observe(t.Context(), plan.Step{}, engine.Record{}); err != diagnostics.ErrContentUnavailable || got.Note == "" {
		t.Fatal("corrupt media lost its diagnostic", got, err)
	}
	if _, err = s.Artifacts(true); err == nil {
		t.Fatal("catalog verified corrupt media")
	}
}

// Proves: TRUST-17, TRUST-18, CONTROLLER-21
func TestPackageRefusals(t *testing.T) {
	s := Store{Root: t.TempDir()}
	w := packageWriter{ctx: t.Context(), dst: io.Discard, remaining: 4}
	if n, err := w.Write([]byte("limit")); n != 0 || err == nil {
		t.Fatal("input limit")
	}
	// A tar.xz containing boot.iso with the four bytes "boot".
	raw, err := base64.StdEncoding.DecodeString("/Td6WFoAAATm1rRGAgAhARYAAAB0L+Wj4Cf/AFxdADEb7OguKRB5+KTPn8oMXP6oSP8m/Rh4c/jh0lFQgELC2hobPYZ0fQDI9o0m5ILN1PHvNTTK6uyO083agBUOyxzcKXulnk5Ua/b1yjX6kJMfIEL2gzB++aOalc8AAFMsSTcPwzonAAF4gFAAAABB5M9escRn+wIAAAAABFla")
	if err != nil {
		t.Fatal(err)
	}
	if a, err := importFixture(t, s, "image", raw, Packaging{}); err != nil || a.Format != "tar.xz" || a.Members["media"].Size != 4 {
		t.Fatal(a, err)
	}
	for _, kind := range []byte{tar.TypeSymlink, tar.TypeLink, tar.TypeFifo} {
		var b bytes.Buffer
		gz := gzip.NewWriter(&b)
		tr := tar.NewWriter(gz)
		if err := tr.WriteHeader(&tar.Header{Name: "boot.iso", Typeflag: kind, Linkname: "other"}); err != nil {
			t.Fatal(err)
		}
		if tr.Close() != nil || gz.Close() != nil {
			t.Fatal("packaging")
		}
		if _, err := importFixture(t, s, "bad", b.Bytes(), Packaging{}); err == nil {
			t.Fatal("special entry")
		}
	}
	if _, err := importFixture(t, s, "truncated", raw[:len(raw)-3], Packaging{}); err == nil {
		t.Fatal("missing compression trailer")
	}
	if _, err := importFixture(t, s, "helm-4.3", []byte("not an executable"), Packaging{}); err == nil {
		t.Fatal("invalid tool")
	}
	tool := rendererBinary(t, "4.3.3")
	tool[18] = 183
	if _, err := importFixture(t, s, "helm-4.3", tool, Packaging{}); err == nil {
		t.Fatal("wrong architecture")
	}
}
