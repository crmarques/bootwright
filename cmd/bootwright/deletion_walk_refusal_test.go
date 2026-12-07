//go:build linux && amd64

package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A purge blocked by an unsafe entry names the context, relative entry and
// reason. An acknowledged purge detaches the context and preserves the entry.
func TestTheDeletionWalkNamesItsContextEntryAndExit(t *testing.T) {
	t.Parallel()
	owner := strconv.Itoa(os.Geteuid()) + ":" + strconv.Itoa(os.Getegid())
	for name, test := range map[string]struct {
		damage func(t *testing.T, base string) string
		reason string
	}{
		"secrets symlink": {
			damage: func(t *testing.T, base string) string {
				entry := filepath.Join(base, "secrets", "unexpected")
				if err := os.Symlink(filepath.Join(base, "context.yaml"), entry); err != nil {
					t.Fatal(err)
				}
				return entry
			},
			reason: "it is a symbolic link",
		},
		"secret mode": {
			damage: func(t *testing.T, base string) string {
				entry := filepath.Join(base, "secrets", "stray")
				if err := os.WriteFile(entry, []byte("stray"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(entry, 0644); err != nil {
					t.Fatal(err)
				}
				return entry
			},
			reason: "it is a regular file owned by " + owner + " with mode 0644",
		},
		"revisions mode": {
			damage: func(t *testing.T, base string) string {
				entry := filepath.Join(base, "desired-state", "revisions")
				if err := os.Chmod(entry, 0755); err != nil {
					t.Fatal(err)
				}
				return entry
			},
			reason: "it is a directory owned by " + owner + " with mode 0755",
		},
		"revision stray": {
			damage: func(t *testing.T, base string) string {
				revisions, err := os.ReadDir(filepath.Join(base, "desired-state", "revisions"))
				if err != nil || len(revisions) == 0 {
					t.Fatalf("the context holds no revision: %v (%v)", revisions, err)
				}
				entry := filepath.Join(base, "desired-state", "revisions", revisions[0].Name(), "stray")
				if err := os.WriteFile(entry, []byte("stray"), 0600); err != nil {
					t.Fatal(err)
				}
				return entry
			},
			reason: "it is not part of a context's layout",
		},
	} {
		t.Run(name, func(t *testing.T) {
			services, repository, input, root := contextFixture(t)
			contextRun(t, services, 0, "context", "init", "--name", "alpha", "--input-dir", input)
			path := test.damage(t, filepath.Join(root, "contexts", "alpha"))
			entry, err := filepath.Rel(root, path)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			want := "  error  context.unsafe-delete\n    context alpha cannot be purged safely at contexts/alpha: context traversal contains unknown or unsafe state: " +
				entry + ": " + test.reason + "\n    Next: detach the context and leave its directory in place with bootwright context delete --name alpha --purge --allow-orphans\n"
			if _, stderr := contextRun(t, services, 1, "context", "delete", "--name", "alpha", "--purge", "--yes"); humanContent(stderr) != humanContent(want) || strings.Contains(stderr, root) {
				t.Fatalf("the purge refused with %q, want %q", stderr, want)
			}
			out, _ := contextRun(t, services, 0, "context", "delete", "--name", "alpha", "--purge", "--allow-orphans", "--yes")
			if !strings.Contains(out, "Context detached") || !strings.Contains(out, "Left in place") {
				t.Fatalf("the acknowledged deletion reported %s", out)
			}
			if after, err := os.Lstat(path); err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Fatalf("the unsafe entry %s changed (%v)", entry, err)
			}
			registry, _, err := repository.View(context.Background())
			if err != nil || len(registry.Contexts) != 0 {
				t.Fatalf("the registry still holds %+v (%v)", registry.Contexts, err)
			}
		})
	}
}

// A state root that is itself a symbolic link is refused as a root of another
// type, as setup reports it, rather than as an unreadable path, with the exit
// an ancestor link has: replacing it with a directory, never the guidance for
// a root nothing repairs.
func TestAStateRootThatIsALinkIsRefusedAsARootOfAnotherType(t *testing.T) {
	t.Parallel()
	owner := strconv.Itoa(os.Geteuid()) + ":" + strconv.Itoa(os.Getegid())
	services, _, input, root := contextFixture(t)
	contextRun(t, services, 0, "context", "init", "--name", "alpha", "--input-dir", input)
	if err := os.Rename(root, root+"-real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root+"-real", root); err != nil {
		t.Fatal(err)
	}
	want := "  error  context.state\n    the state root is a symbolic link owned by " + owner + " with mode 0777, but it must be a directory owned by " +
		owner + " with mode 0700\n    Next: replace " + root + " with a directory, such as the directory the link names or a mount of that storage, then repeat the command\n"
	if _, stderr := contextRun(t, services, 1, "context", "list"); humanContent(stderr) != humanContent(want) {
		t.Fatalf("context list refused with %q, want %q", stderr, want)
	}
}
