package runner

import (
	"os"
	"path/filepath"
	"testing"
)

// Proves: ARCHITECTURE-5, ARCHITECTURE-6, ARCHITECTURE-S3
func TestLendIsPrivateAndRemovedOnRelease(t *testing.T) {
	paths, release, err := Lend(map[string][]byte{"password": []byte("fixture-secret")})
	if err != nil {
		t.Fatal(err)
	}
	path := paths["password"]
	dir := filepath.Dir(path)
	if filepath.Dir(dir) != "/dev/shm" {
		t.Fatalf("lent material is not on a memory-backed filesystem: %s", path)
	}
	for file, want := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s mode %v, want %v (%v)", file, info, want, err)
		}
	}
	release()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("lent material outlived its release: %v", err)
	}
}
