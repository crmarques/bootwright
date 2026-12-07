package tooling_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBuildStampIdentifiesModifiedAndUntrackedTrees(t *testing.T) {
	t.Parallel()
	makefile, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("Makefile", string(makefile))
	write(".gitignore", "/out/\n")
	write("tracked", "original\n")
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "build stamp fixture")
	head := gitIn(t, dir, "rev-parse", "HEAD")
	devel := "devel+" + head
	read := func(wantVersion, wantSource string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "make", "-s", "-f", "Makefile", "-f", "-", "print-stamp")
		cmd.Dir = dir
		cmd.Env = slices.DeleteFunc(os.Environ(), func(setting string) bool {
			key, _, _ := strings.Cut(setting, "=")
			return slices.Contains([]string{"VERSION", "COMMIT", "SOURCE", "MAKEFLAGS", "MFLAGS"}, key)
		})
		cmd.Stdin = strings.NewReader("print-stamp:\n\t@printf '%s\\n' '$(VERSION)' '$(COMMIT)' '$(SOURCE)'\n")
		out, err := cmd.CombinedOutput()
		want := wantVersion + "\n" + head + "\n" + wantSource + "\n"
		if err != nil || string(out) != want {
			t.Fatalf("stamp = %q (%v), want %q", out, err, want)
		}
	}
	read(devel, "clean")
	gitIn(t, dir, "tag", "v0.2.0")
	read("v0.2.0", "clean")
	if err := os.Mkdir(filepath.Join(dir, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	write("out/build", "ignored\n")
	read("v0.2.0", "clean")
	write("untracked", "new\n")
	read(devel+".dirty", "modified")
	if err := os.Remove(filepath.Join(dir, "untracked")); err != nil {
		t.Fatal(err)
	}
	write("tracked", "edited\n")
	read(devel+".dirty", "modified")
}
