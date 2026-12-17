package controller

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Proves: CONTROLLER-14.
func TestPackageInstallKeepsItsOutput(t *testing.T) {
	h, _ := fixture(t)
	if err := os.Mkdir(h.logs, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := h.directory(h.store.Root, true); err != nil {
		t.Fatal(err)
	}
	h.run = func(ctx context.Context, cmd string, args ...string) error {
		if cmd == "dnf" {
			w, _ := ctx.Value(outputKey{}).(io.Writer)
			if w == nil {
				t.Fatal("dnf ran without an output log")
			}
			_, _ = io.WriteString(w, "Installed: skopeo\n")
		}
		return nil
	}
	if err := h.PreparePackages(t.Context(), []string{"skopeo"}); err != nil {
		t.Fatal(err)
	}
	logs, err := filepath.Glob(filepath.Join(h.logs, "packages-*.output"))
	if err != nil || len(logs) != 1 {
		t.Fatal(logs, err)
	}
	info, err := os.Stat(logs[0])
	data, _ := os.ReadFile(logs[0])
	if err != nil || info.Mode().Perm() != 0600 || !strings.Contains(string(data), "Installed: skopeo") {
		t.Fatal(info, err, string(data))
	}
}
