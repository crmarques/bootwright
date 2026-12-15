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
		data, err := os.ReadFile("/usr/bin/true")
		if err != nil {
			return err
		}
		z := gzip.NewWriter(w)
		a := tar.NewWriter(z)
		for _, name := range []string{"oc", "kubectl"} {
			if err := a.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(data))}); err != nil {
				return err
			}
			if _, err := a.Write(data); err != nil {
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
	// Proves: CONTROLLER-21, CONTROLLER-36
	pin, err := s.CatalogPin("openshift-clients", "4.21.1")
	if err != nil || pin.ArtifactSHA256 != a.Digest {
		t.Fatal(pin, err)
	}
	changed := pin
	changed.KubectlMember = "other/kubectl"
	if _, err = s.Client("oc", changed); err == nil {
		t.Fatal("member changed under the same download")
	}
	view, closeView, err := s.TemporaryClients()
	if err != nil {
		t.Fatal(err)
	}
	defer closeView()
	if _, err = view.Client("oc", pin); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Root + "/clients"); !os.IsNotExist(err) {
		t.Fatal("check populated the client cache")
	}
	file, err := s.Client("oc", pin)
	if err != nil {
		t.Fatal(err)
	}
	changed = pin
	changed.Version = "4.21.2"
	if _, err = s.Client("oc", changed); err == nil {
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
	if _, err = view.Client("oc", pin); err == nil {
		t.Fatal("check accepted altered cached client")
	}
	if _, err = s.Client("kubectl", pin); err == nil {
		t.Fatal("trusted altered sibling")
	}
}

// Proves: CONTROLLER-21, CONTROLLER-39, TRUST-17
func TestClientHardLink(t *testing.T) {
	for _, link := range []string{"oc", "../oc", "other"} {
		s := Store{Root: t.TempDir()}
		_, err := s.AddArtifact(t.Context(), "openshift-clients-4.22.22", "fixture", "", func(w io.Writer) error {
			b, err := os.ReadFile("/usr/bin/true")
			if err != nil {
				return err
			}
			z := gzip.NewWriter(w)
			a := tar.NewWriter(z)
			if err = a.WriteHeader(&tar.Header{Name: "oc", Mode: 0755, Size: int64(len(b))}); err != nil {
				return err
			}
			if _, err = a.Write(b); err != nil {
				return err
			}
			if err = a.WriteHeader(&tar.Header{Name: "kubectl", Typeflag: tar.TypeLink, Linkname: link}); err != nil {
				return err
			}
			if err = a.Close(); err != nil {
				return err
			}
			return z.Close()
		}, func(Artifact) (bool, error) { return true, nil })
		if link != "oc" {
			if err == nil {
				t.Fatal("accepted foreign link")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		pin, err := s.CatalogPin("openshift-clients", "4.22.22")
		if err != nil || pin.SHA256 != pin.KubectlSHA256 {
			t.Fatal("pair digest mismatch")
		}
		a, err := s.Client("oc", pin)
		if err != nil {
			t.Fatal(err)
		}
		b, err := s.Client("kubectl", pin)
		if err != nil {
			t.Fatal(err)
		}
		left, err := os.Lstat(a)
		if err != nil {
			t.Fatal(err)
		}
		right, err := os.Lstat(b)
		if err != nil || !right.Mode().IsRegular() || os.SameFile(left, right) {
			t.Fatal("expected independent copies")
		}
	}
}
