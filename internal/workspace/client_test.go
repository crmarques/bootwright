package workspace

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"testing"
)

func TestVersionedClient(t *testing.T) {
	s := Store{Root: t.TempDir()}
	source := func(w io.Writer) error {
		z := gzip.NewWriter(w)
		a := tar.NewWriter(z)
		for _, name := range []string{"oc", "kubectl"} {
			if err := a.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(name))}); err != nil {
				return err
			}
			if _, err := io.WriteString(a, name); err != nil {
				return err
			}
		}
		if err := a.Close(); err != nil {
			return err
		}
		return z.Close()
	}
	a, err := s.AddArtifact(t.Context(), "openshift-clients-4.21.1", "fixture", "", source, func(Artifact) (bool, error) { return true, nil })
	if err != nil {
		t.Fatal(err)
	}
	// Proves: CONTROLLER-36
	view, closeView, err := s.TemporaryClients()
	if err != nil {
		t.Fatal(err)
	}
	defer closeView()
	if _, err = view.Client("oc", "4.21.1", a.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Root + "/clients"); !os.IsNotExist(err) {
		t.Fatal("check populated the client cache")
	}
	file, err := s.Client("oc", "4.21.1", a.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Client("oc", "4.21.2", a.Digest); err == nil {
		t.Fatal("used another release")
	}
	if err = os.Chmod(file, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("xx"), 0500); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(file, 0500); err != nil {
		t.Fatal(err)
	}
	if _, err = view.Client("oc", "4.21.1", a.Digest); err == nil {
		t.Fatal("check accepted altered cached client")
	}
	if _, err = s.Client("kubectl", "4.21.1", a.Digest); err == nil {
		t.Fatal("trusted altered sibling")
	}
}
