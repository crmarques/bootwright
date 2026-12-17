package protected

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".part") {
			names = append(names, e.Name())
		}
	}
	return names
}

// Proves: CONTROLLER-48
func TestReplaceInput(t *testing.T) {
	ctx := t.Context()
	t.Run("a new file and directory get the default owner and mode", func(t *testing.T) {
		dir := Sandbox(t)
		if err := ReplaceInput(ctx, "trust/signers/vendor.asc", []byte("key\n")); err != nil {
			t.Fatal(err)
		}
		for path, mode := range map[string]os.FileMode{"trust": 0o755, "trust/signers": 0o755, "trust/signers/vendor.asc": 0o644} {
			info, err := os.Lstat(filepath.Join(dir, path))
			if err != nil || info.Mode().Perm() != mode || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
				t.Fatal(path, info.Mode(), err)
			}
		}
		if data, err := InputBytes("trust/signers/vendor.asc", 64); err != nil || string(data) != "key\n" {
			t.Fatal(string(data), err)
		}
	})
	t.Run("a replacement keeps the mode of the file it replaces", func(t *testing.T) {
		dir := Sandbox(t)
		file := filepath.Join(dir, "tools.json")
		if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := ReplaceInput(ctx, "tools.json", []byte("{\"revoked\":[]}\n")); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Lstat(file); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatal(info, err)
		}
	})
	t.Run("a failed write leaves the old file and no partial one", func(t *testing.T) {
		dir := Sandbox(t)
		file := filepath.Join(dir, "tools.json")
		if err := os.WriteFile(file, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if err := ReplaceInput(cancelled, "tools.json", []byte("new\n")); !errors.Is(err, context.Canceled) {
			t.Fatal("the cancellation did not fire", err)
		}
		if os.Geteuid() != 0 {
			owner = [2]int{0, 0}
			if err := ReplaceInput(ctx, "other.json", []byte("new\n")); !errors.Is(err, os.ErrPermission) {
				t.Fatal("the ownership failure did not fire", err)
			}
			if _, err := os.Lstat(filepath.Join(dir, "other.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("a partial new file", err)
			}
		}
		if data, err := os.ReadFile(file); err != nil || string(data) != "{}\n" || len(leftovers(t, dir)) != 0 {
			t.Fatal(string(data), err, leftovers(t, dir))
		}
	})
	t.Run("an unsafe file is not replaced", func(t *testing.T) {
		dir := Sandbox(t)
		if err := os.Symlink("/dev/null", filepath.Join(dir, "tools.json")); err != nil {
			t.Fatal(err)
		}
		if err := ReplaceInput(ctx, "tools.json", []byte("{}\n")); !errors.Is(err, ErrMissing) {
			t.Fatal(err)
		}
	})
}

// Proves: CONTROLLER-48
func TestRemoveInputAndLock(t *testing.T) {
	dir := Sandbox(t)
	if err := RemoveInput("trust/signers/absent.asc"); err != nil {
		t.Fatal("absent directory", err)
	}
	if err := ReplaceInput(t.Context(), "trust/signers/vendor.asc", []byte("key\n")); err != nil {
		t.Fatal(err)
	}
	if err := RemoveInput("trust/signers/vendor.asc"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "trust/signers/vendor.asc")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	release, err := Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Lock(); !errors.Is(err, ErrBusy) {
		t.Fatal("a second writer", err)
	}
	release()
	again, err := Lock()
	if err != nil {
		t.Fatal(err)
	}
	again()
}
