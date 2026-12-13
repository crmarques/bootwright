package runner

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestVendorLayer(t *testing.T) {
	dir := t.TempDir()
	add := func(name, value string) (string, descriptor) {
		var buf bytes.Buffer
		w := tar.NewWriter(&buf)
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(value)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "layer")
		if err := os.WriteFile(file, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return file, descriptor{Digest: imageSum(buf.Bytes()), Size: int64(buf.Len())}
	}
	keep := func(name string) bool { return name == "release/script" }
	file, d := add("release/script", "first")
	files := map[string][]byte{}
	if err := readLayer(file, d, keep, files); err != nil || string(files["release/script"]) != "first" {
		t.Fatal(err)
	}
	file, d2 := add("release/script", "other")
	if readLayer(file, d, keep, files) == nil {
		t.Fatal("digest mismatch ignored")
	}
	if err := readLayer(file, d2, keep, files); err != nil || string(files["release/script"]) != "other" {
		t.Fatal(err)
	}
	file, d = add("release/.wh.script", "")
	if err := readLayer(file, d, keep, files); err != nil || len(files) != 0 {
		t.Fatal("removed script retained")
	}
}
