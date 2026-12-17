package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/nativefs"
)

// baseTree lays out a synthetic host prefix with python3.12, its standard
// library and lib-dynload, and the platform python3 link.
func baseTree(t *testing.T) (nativefs.Ownership, string, string) {
	t.Helper()
	root := t.TempDir()
	usr := filepath.Join(root, "usr")
	stdlib := filepath.Join(usr, "lib64", "python3.12")
	for _, dir := range []string{filepath.Join(usr, "bin"), filepath.Join(stdlib, "lib-dynload"), filepath.Join(stdlib, "json")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(usr, "bin", "python3.12"), []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("python3.12", filepath.Join(usr, "bin", "python3")); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{filepath.Join(stdlib, "os.py"), filepath.Join(stdlib, "json", "sitecustomize.py")} {
		if err := os.WriteFile(file, nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	return nativefs.Ownership{Top: root, Owners: nativefs.AccountOwner(uint32(os.Geteuid()))}, filepath.Join(usr, "bin", "python3"), stdlib
}

// Proves: CONTROLLER-42.
func TestBaseInterpreterIsWalkedOutsideThePinnedTree(t *testing.T) {
	guard, python, stdlib := baseTree(t)
	dirs, err := baseInterpreter(guard, python)
	if err != nil || len(dirs) != 2 || dirs[0] != stdlib || dirs[1] != filepath.Join(stdlib, "lib-dynload") {
		t.Fatalf("a clean base interpreter: %v %v", dirs, err)
	}
	for _, test := range []struct {
		name  string
		spoil func(t *testing.T, stdlib string)
	}{
		{"group-writable stdlib", func(t *testing.T, stdlib string) { chmod(t, stdlib, 0775) }},
		{"other-writable lib-dynload", func(t *testing.T, stdlib string) { chmod(t, filepath.Join(stdlib, "lib-dynload"), 0757) }},
		{"group-writable prefix", func(t *testing.T, stdlib string) { chmod(t, filepath.Dir(filepath.Dir(stdlib)), 0775) }},
		{"group-writable executable", func(t *testing.T, stdlib string) {
			chmod(t, filepath.Join(filepath.Dir(filepath.Dir(stdlib)), "bin", "python3.12"), 0775)
		}},
		{"missing lib-dynload", func(t *testing.T, stdlib string) { remove(t, filepath.Join(stdlib, "lib-dynload")) }},
		{"sitecustomize source", func(t *testing.T, stdlib string) { touch(t, filepath.Join(stdlib, "sitecustomize.py")) }},
		{"usercustomize bytecode", func(t *testing.T, stdlib string) { touch(t, filepath.Join(stdlib, "usercustomize.pyc")) }},
		{"sitecustomize extension", func(t *testing.T, stdlib string) {
			touch(t, filepath.Join(stdlib, "lib-dynload", "sitecustomize.cpython-312-x86_64-linux-gnu.so"))
		}},
		{"sitecustomize package", func(t *testing.T, stdlib string) {
			if err := os.Mkdir(filepath.Join(stdlib, "sitecustomize"), 0755); err != nil {
				t.Fatal(err)
			}
		}},
		{"path file", func(t *testing.T, stdlib string) { touch(t, filepath.Join(stdlib, "hook.pth")) }},
		{"writable stdlib archive", func(t *testing.T, stdlib string) {
			archive := filepath.Join(filepath.Dir(stdlib), "python312.zip")
			touch(t, archive)
			chmod(t, archive, 0666)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			guard, python, stdlib := baseTree(t)
			test.spoil(t, stdlib)
			if _, err := baseInterpreter(guard, python); err == nil || !strings.HasPrefix(err.Error(), "controller.interpreter-unsafe:") {
				t.Fatalf("admitted: %v", err)
			}
		})
	}
	guard, python, _ = baseTree(t)
	if err := os.Rename(filepath.Join(filepath.Dir(python), "python3.12"), filepath.Join(filepath.Dir(python), "python-custom")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(python); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("python-custom", python); err != nil {
		t.Fatal(err)
	}
	if _, err := baseInterpreter(guard, python); err == nil {
		t.Fatal("an unversioned executable fixes no standard library")
	}
}

// Proves: CONTROLLER-42.
func TestProbeHoldsTheInterpreterToTheWalkedStdlib(t *testing.T) {
	guard, python, stdlib := baseTree(t)
	writeInterpreter(t, python, "printf '%s\\n' 3.12 "+stdlib+" "+filepath.Join(stdlib, "lib-dynload"))
	if abi, err := probeBase(t.Context(), guard, python); err != nil || abi != "3.12" {
		t.Fatalf("a matching report: %q %v", abi, err)
	}
	writeInterpreter(t, python, "printf '%s\\n' 3.12 /opt/python3.12 /opt/python3.12/lib-dynload")
	if _, err := probeBase(t.Context(), guard, python); err == nil || !strings.HasPrefix(err.Error(), "controller.interpreter-unsafe:") {
		t.Fatalf("a foreign standard library: %v", err)
	}
	touch(t, filepath.Join(stdlib, "sitecustomize.py"))
	marker := filepath.Join(t.TempDir(), "ran")
	writeInterpreter(t, python, "touch "+marker)
	if _, err := probeBase(t.Context(), guard, python); err == nil {
		t.Fatal("a startup hook was admitted")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("the interpreter ran before the walk refused it")
	}
}

func writeInterpreter(t *testing.T, python, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(filepath.Dir(python), "python3.12"), []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}
