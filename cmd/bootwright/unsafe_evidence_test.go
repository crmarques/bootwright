//go:build linux && amd64

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Unsafe mutation evidence blocks ordinary operations. An acknowledged purge
// detaches the context and preserves the original entry and its target.
func TestUnsafeEvidenceIsRefusedNamingItsContextEntryAndExit(t *testing.T) {
	t.Parallel()
	prefix := "  error  context.state\n    context alpha cannot be verified: contexts/alpha/state/mutation.json: "
	suffix := "\n    Next: detach the context and leave its directory in place with bootwright context delete --name alpha --purge --allow-orphans\n"
	for name, damage := range map[string]func(evidence, outside string) error{
		"permissions": func(evidence, _ string) error { return os.Chmod(evidence, 0644) },
		"symlink": func(evidence, outside string) error {
			if err := os.Rename(evidence, outside); err != nil {
				return err
			}
			return os.Symlink(outside, evidence)
		},
		"hard link": func(evidence, outside string) error { return os.Link(evidence, outside) },
		"fifo": func(evidence, _ string) error {
			if err := os.Remove(evidence); err != nil {
				return err
			}
			return syscall.Mkfifo(evidence, 0600)
		},
		"directory": func(evidence, _ string) error {
			if err := os.Remove(evidence); err != nil {
				return err
			}
			return os.Mkdir(evidence, 0700)
		},
	} {
		t.Run(name, func(t *testing.T) {
			services, repository, input, root := contextFixture(t)
			contextRun(t, services, 0, "context", "init", "--name", "alpha", "--input-dir", input)
			evidence := filepath.Join(root, "contexts", "alpha", "state", "mutation.json")
			outside := filepath.Join(filepath.Dir(root), "outside.json")
			original, err := os.ReadFile(evidence)
			if err != nil {
				t.Fatal(err)
			}
			if err := damage(evidence, outside); err != nil {
				t.Fatal(err)
			}
			before, err := os.Lstat(evidence)
			if err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{
				{"context", "update", "--name", "alpha", "--input-dir", input, "--yes"},
				{"status", "--context", "alpha"},
				{"apply", "--context", "alpha", "--yes"},
				{"destroy", "--context", "alpha", "--yes"},
			} {
				_, stderr := contextRun(t, services, refusalStatus(args[0]), args...)
				if !strings.HasPrefix(humanContent(stderr), humanContent(prefix)) || !strings.HasSuffix(humanContent(stderr), humanContent(suffix)) || strings.Contains(stderr, root) {
					t.Fatalf("%v refused with %q", args, stderr)
				}
			}
			_, stderr := contextRun(t, services, 1, "context", "delete", "--name", "alpha", "--purge", "--yes")
			if !strings.HasPrefix(humanContent(stderr), humanContent("  error  context.unsafe-delete\n")) ||
				!strings.Contains(stderr, "contexts/alpha/state/mutation.json") ||
				!strings.HasSuffix(humanContent(stderr), humanContent(suffix)) || strings.Contains(stderr, root) {
				t.Fatalf("the purge refused with %q", stderr)
			}
			out, _ := contextRun(t, services, 0, "context", "delete", "--name", "alpha", "--purge", "--allow-orphans", "--yes")
			if !strings.Contains(out, "Context detached") || !strings.Contains(out, "Left in place") || !strings.Contains(out, "Orphans abandoned  true") {
				t.Fatalf("the acknowledged deletion reported %s", out)
			}
			registry, _, err := repository.View(context.Background())
			if err != nil || len(registry.Contexts) != 0 {
				t.Fatalf("the registry still holds %+v (%v)", registry.Contexts, err)
			}
			if after, err := os.Lstat(evidence); err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Fatalf("the unsafe evidence changed (%v)", err)
			}
			if name == "symlink" || name == "hard link" {
				if kept, err := os.ReadFile(outside); err != nil || string(kept) != string(original) {
					t.Fatalf("the out-of-store target changed: %q (%v)", kept, err)
				}
			}
		})
	}
}
