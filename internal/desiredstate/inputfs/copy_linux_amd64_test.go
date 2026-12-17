//go:build linux && amd64

package inputfs

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCopySource(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(file, []byte("text"), 0600); err != nil {
		t.Fatal(err)
	}
	dirs, files, err := (Reader{}).CopySource(t.Context(), file)
	if err != nil || len(dirs) != 0 || len(files) != 1 || files[0].Path() != "." {
		t.Fatal(dirs, files, err)
	}
	sub := filepath.Join(dir, ".git")
	if err = os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	dirs, files, err = (Reader{}).CopySource(t.Context(), dir)
	if err != nil || !slices.Equal(dirs, []string{".", ".git"}) || len(files) != 1 || files[0].Path() != "sample.txt" {
		t.Fatal(dirs, files, err)
	}
	if err = os.Symlink(file, filepath.Join(sub, "link")); err != nil {
		t.Fatal(err)
	}
	if _, _, err = (Reader{}).CopySource(t.Context(), dir); err == nil {
		t.Fatal("copied hidden symlink")
	}
}
