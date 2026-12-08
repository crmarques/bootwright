//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

const missingRevision = "rev-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func retainedFixture(t *testing.T) (*Store, contexts.Record, contexts.Record) {
	t.Helper()
	ctx := context.Background()
	store, sources := fixture(t)
	retained := publish(t, store, "example", sources)
	pending := mutationBytes(t, reconciliation.Evidence{Operation: reconciliation.MutationPending, Ownership: reconciliation.OwnershipRetained})
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		return tx.PublishEvidence(ctx, pending)
	}); err != nil {
		t.Fatal(err)
	}
	sources.Files[0] = desiredstate.NewSourceFile(sources.Files[0].Path(), []byte("version: updated\n"))
	if err := replaceInput(store, retained, sources); err != nil {
		t.Fatal(err)
	}
	selected := requireSelectedInput(t, store, retained, []byte("version: updated\n"), 2)
	if selected.Revision == retained.Revision {
		t.Fatal("the update selected no new revision")
	}
	return store, retained, selected
}

func readRevision(t *testing.T, store *Store, id string) (desiredstate.Sources, error) {
	t.Helper()
	var sources desiredstate.Sources
	var readErr error
	if err := store.ReadLifecycle(context.Background(), "example", func(view lifecycle.View) error {
		sources, readErr = view.Revision(context.Background(), id)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return sources, readErr
}

func refusedWith(t *testing.T, err error, message string) {
	t.Helper()
	expectState(t, err)
	if got := diagnostics.Of(err)[0].Message; !strings.Contains(got, message) {
		t.Fatalf("refusal %q does not say %q", got, message)
	}
}

func retainedPath(store *Store, record contexts.Record, revision string, names ...string) string {
	return filepath.Join(append([]string{revisionDirectory(store, record), revision}, names...)...)
}

func replaceFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, relative)
		if entry.IsDir() {
			if err := os.Mkdir(target, 0700); err != nil {
				return err
			}
			return os.Chmod(target, 0700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestARetainedRevisionReadsItsOwnBytes(t *testing.T) {
	t.Parallel()
	store, retained, _ := retainedFixture(t)
	if err := store.ReadLifecycle(context.Background(), "example", func(view lifecycle.View) error {
		sources, err := view.Revision(context.Background(), retained.Revision)
		if err != nil {
			t.Fatalf("the retained revision did not read: %+v", diagnostics.Of(err))
		}
		if len(sources.Files) != 1 || string(sources.Files[0].Bytes()) != "version: original\n" || sources.Files[0].Path() != view.Inputs().Files[0].Path() {
			t.Fatalf("the retained revision read %+v", sources)
		}
		if string(view.Inputs().Files[0].Bytes()) != "version: updated\n" {
			t.Fatalf("reading a retained revision changed the view's inputs to %q", view.Inputs().Files[0].Bytes())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTheSelectedRevisionReadsAsTheViewsInputs(t *testing.T) {
	t.Parallel()
	store, _, selected := retainedFixture(t)
	if err := store.RunLifecycle(context.Background(), "example", func(view lifecycle.RunView) error {
		sources, err := view.Revision(context.Background(), selected.Revision)
		if err != nil || !reflect.DeepEqual(sources, view.Inputs()) {
			t.Fatalf("the selected revision read %+v (%v), want the view's inputs", sources, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestARevisionReadRefusesAnInvalidOrMissingIdentity(t *testing.T) {
	t.Parallel()
	store, _, _ := retainedFixture(t)
	for id, message := range map[string]string{
		"":              "the input revision identity is invalid",
		"bad":           "the input revision identity is invalid",
		"rev-x/../y":    "the input revision identity is invalid",
		missingRevision: "referenced input revision is missing or unsafe",
	} {
		_, err := readRevision(t, store, id)
		refusedWith(t, err, message)
	}
}

func TestARevisionReadRefusesALinkedOrSubstitutedDirectory(t *testing.T) {
	t.Parallel()
	t.Run("a linked revision directory", func(t *testing.T) {
		store, retained, _ := retainedFixture(t)
		path := retainedPath(store, retained, retained.Revision)
		aside := filepath.Join(filepath.Dir(store.options.Root), "aside")
		if err := os.Rename(path, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(aside, path); err != nil {
			t.Fatal(err)
		}
		_, err := readRevision(t, store, retained.Revision)
		refusedWith(t, err, "referenced input revision is missing or unsafe")
	})
	t.Run("a linked blob", func(t *testing.T) {
		store, retained, _ := retainedFixture(t)
		blob := retainedPath(store, retained, retained.Revision, blobName(0))
		aside := filepath.Join(filepath.Dir(store.options.Root), "blob")
		if err := os.Rename(blob, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(aside, blob); err != nil {
			t.Fatal(err)
		}
		_, err := readRevision(t, store, retained.Revision)
		refusedWith(t, err, "too many levels of symbolic links")
	})
	t.Run("a context directory substituted while the view is held", func(t *testing.T) {
		store, retained, _ := retainedFixture(t)
		contextPath := filepath.Join(store.options.Root, "contexts", "example")
		if err := store.ReadLifecycle(context.Background(), "example", func(view lifecycle.View) error {
			moved := filepath.Join(store.options.Root, "contexts", "moved")
			if err := os.Rename(contextPath, moved); err != nil {
				t.Fatal(err)
			}
			copyTree(t, moved, contextPath)
			_, err := view.Revision(context.Background(), retained.Revision)
			refusedWith(t, err, "context directory was replaced")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestARevisionReadRefusesAManifestOfAnotherContextOrRevision(t *testing.T) {
	t.Parallel()
	t.Run("another revision", func(t *testing.T) {
		store, retained, selected := retainedFixture(t)
		data, err := os.ReadFile(retainedPath(store, retained, selected.Revision, "manifest.json"))
		if err != nil {
			t.Fatal(err)
		}
		replaceFile(t, retainedPath(store, retained, retained.Revision, "manifest.json"), data)
		_, err = readRevision(t, store, retained.Revision)
		refusedWith(t, err, "input manifest differs from its recorded publication")
	})
	t.Run("another context", func(t *testing.T) {
		store, retained, _ := retainedFixture(t)
		input := filepath.Join(filepath.Dir(store.options.Root), "other-input")
		if err := os.Mkdir(input, 0700); err != nil {
			t.Fatal(err)
		}
		other := publish(t, store, "other", desiredstate.Sources{Roots: []string{input}, Files: []desiredstate.SourceFile{
			desiredstate.NewSourceFile(filepath.Join(input, "environment.yaml"), []byte("version: other\n")),
		}})
		copyTree(t, retainedPath(store, other, other.Revision), retainedPath(store, retained, other.Revision))
		_, err := readRevision(t, store, other.Revision)
		refusedWith(t, err, "input manifest identity is invalid")
	})
}

func TestARevisionReadRefusesATamperedBlob(t *testing.T) {
	t.Parallel()
	store, retained, _ := retainedFixture(t)
	replaceFile(t, retainedPath(store, retained, retained.Revision, blobName(0)), []byte("version: tampered\n"))
	_, err := readRevision(t, store, retained.Revision)
	refusedWith(t, err, "frozen input length, digest or encoding is inconsistent")
}

func TestReselectingRetainedYAMLFromAnotherCheckoutKeepsItsRevisionAndProvenance(t *testing.T) {
	t.Parallel()
	store, original, selected := retainedFixture(t)
	moved := filepath.Join(filepath.Dir(store.options.Root), "another-checkout")
	if err := os.Mkdir(moved, 0700); err != nil {
		t.Fatal(err)
	}
	sources := desiredstate.Sources{Roots: []string{moved}, Files: []desiredstate.SourceFile{
		desiredstate.NewSourceFile(filepath.Join(moved, "environment.yaml"), []byte("version: original\n")),
	}}
	reselected := publish(t, store, original.Name, sources)
	if reselected.Revision != original.Revision || reselected.EnvironmentDirectory != original.EnvironmentDirectory ||
		reselected.SelectionSequence != selected.SelectionSequence+1 || len(reselected.Revision) != len("rev-")+64 {
		t.Fatalf("reselected %+v, expected original revision and a new selection", reselected)
	}
	if frozen, err := readRevision(t, store, reselected.Revision); err != nil || len(frozen.Roots) != 1 || frozen.Roots[0] != original.EnvironmentDirectory {
		t.Fatalf("retained provenance %+v, %v", frozen.Roots, err)
	}
}

// A corrupt unselected address is set aside, never repaired in place, and
// its files are frozen again under the same address.
func TestAnExistingCorruptContentAddressIsRepublishedFromTheProposedFiles(t *testing.T) {
	t.Parallel()
	store, original, _ := retainedFixture(t)
	path := retainedPath(store, original, original.Revision, blobName(0))
	tampered := []byte("version: altered!\n")
	replaceFile(t, path, tampered)
	proposed := desiredstate.Sources{Roots: []string{original.EnvironmentDirectory}, Files: []desiredstate.SourceFile{
		desiredstate.NewSourceFile(filepath.Join(original.EnvironmentDirectory, "environment.yaml"), []byte("version: original\n")),
	}}
	republished, err := tryPublish(store, original.Name, proposed)
	if err != nil || republished.Revision != original.Revision {
		t.Fatalf("republication = %+v (%v), want the original address", republished, err)
	}
	if current, err := os.ReadFile(path); err != nil || bytes.Equal(current, tampered) || !bytes.Equal(current, []byte("version: original\n")) {
		t.Fatalf("the address holds %q (%v), want the proposed files", current, err)
	}
}

func TestAnUnchangedAddressCannotRebaseTheCurrentlySelectedProvenance(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	selected := publish(t, store, "example", sources)
	moved := filepath.Join(filepath.Dir(store.options.Root), "rebased")
	manifestPath := retainedPath(store, selected, selected.Revision, "manifest.json")
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var frozen manifest
	if err := decodeRecord(manifestBytes, maxManifest, &frozen); err != nil {
		t.Fatal(err)
	}
	frozen.InputDirectory, frozen.EnvironmentDirectory = moved, moved
	manifestBytes, err = encodeRecord(frozen, maxManifest)
	if err != nil {
		t.Fatal(err)
	}
	registryPath := filepath.Join(store.options.Root, "registry.json")
	before, err := os.ReadFile(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	err = store.Transact(t.Context(), true, sources.Roots, func(generic contexts.Transaction) error {
		tx := generic.(*transaction)
		if _, err := tx.MutationState(t.Context(), selected.Name); err != nil {
			t.Fatal(err)
		}
		input, err := kernel.OpenDirectory(tx.leases[selected.Name], "desired-state")
		if err != nil {
			t.Fatal(err)
		}
		defer input.File.Close()
		revisions, err := kernel.OpenDirectory(input, "revisions")
		if err != nil {
			t.Fatal(err)
		}
		defer revisions.File.Close()
		candidate, _, err := prepareManifest(selected.Name, selected.EnvironmentDirectory, sources)
		if err != nil {
			t.Fatal(err)
		}
		// Replace both records after acquiring the lease so the registry's
		// provenance check, not the earlier mapping or seal proof, decides.
		replaceFile(t, manifestPath, manifestBytes)
		replaceFile(t, retainedPath(store, selected, selected.Revision, manifestSealName), []byte(digest(manifestBytes)+"\n"))
		_, _, err = tx.reuseFrozenRevision(t.Context(), selected, candidate, revisions)
		return err
	})
	refusedWith(t, err, "input manifest identity is invalid")
	after, err := os.ReadFile(registryPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the registry or selection receipt head changed: %v", err)
	}
}

// A retained manifest that differs from its publication is damage: the
// republication sets it aside and freezes the same files again.
func TestReselectRepublishesARetainedRevisionWhoseProvenanceDiffersFromItsPublication(t *testing.T) {
	t.Parallel()
	store, original, selected := retainedFixture(t)
	moved := filepath.Join(filepath.Dir(store.options.Root), "rebased")
	manifestPath := retainedPath(store, original, original.Revision, manifestName)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var frozen manifest
	if err := decodeRecord(data, maxManifest, &frozen); err != nil {
		t.Fatal(err)
	}
	frozen.InputDirectory, frozen.EnvironmentDirectory = moved, moved
	data, err = encodeRecord(frozen, maxManifest)
	if err != nil {
		t.Fatal(err)
	}
	replaceFile(t, manifestPath, data)
	input := original.EnvironmentDirectory
	proposed := desiredstate.Sources{Roots: []string{input}, Files: []desiredstate.SourceFile{
		desiredstate.NewSourceFile(filepath.Join(input, "environment.yaml"), []byte("version: original\n")),
	}}
	after, err := tryPublish(store, original.Name, proposed)
	if err != nil || after.Revision != original.Revision || after.EnvironmentDirectory != input {
		t.Fatalf("the republication selected %+v (%v)", after, err)
	}
	requireSelectedInput(t, store, selected, []byte("version: original\n"), 2)
	data, err = os.ReadFile(manifestPath)
	if err != nil || decodeRecord(data, maxManifest, &frozen) != nil || frozen.InputDirectory != input {
		t.Fatalf("the republished manifest names %q (%v)", frozen.InputDirectory, err)
	}
}

func TestAnUnselectedRevisionCanBeReusedOnlyAfterItsCompleteRename(t *testing.T) {
	for _, point := range []checkpoint{checkpointBeforeRevisionRename, checkpointAfterRevisionRename} {
		t.Run(string(point), func(t *testing.T) {
			store, sources := fixture(t)
			prior := publish(t, store, "example", sources)
			sources.Files[0] = desiredstate.NewSourceFile(sources.Files[0].Path(), []byte("version: next\n"))
			proposed, _, err := prepareManifest(prior.Name, prior.EnvironmentDirectory, sources)
			if err != nil {
				t.Fatal(err)
			}
			interrupted := errors.New("publication interrupted")
			store.fail = func(name string) error {
				if name == string(point) {
					return interrupted
				}
				return nil
			}
			if _, err := tryPublish(store, prior.Name, sources); err == nil {
				t.Fatal("the interruption did not prevent selection")
			}
			store.fail = nil
			count := 1
			if point == checkpointAfterRevisionRename {
				count++
			}
			stillSelected := requireSelectedInput(t, store, prior, []byte("version: original\n"), count)
			if stillSelected.Revision != prior.Revision || stillSelected.SelectionSequence != prior.SelectionSequence {
				t.Fatalf("interruption changed the selection: %+v", stillSelected)
			}
			final := retainedPath(store, prior, proposed.Revision)
			_, err = os.Stat(final)
			if point == checkpointBeforeRevisionRename && !errors.Is(err, os.ErrNotExist) ||
				point == checkpointAfterRevisionRename && err != nil {
				t.Fatalf("unexpected final visibility at %s: %v", point, err)
			}
			after := publish(t, store, prior.Name, sources)
			if after.Revision != proposed.Revision || after.SelectionSequence != prior.SelectionSequence+1 {
				t.Fatalf("retry selected %+v", after)
			}
		})
	}
}

func TestARevisionReadRefusesAfterItsCallbackReturned(t *testing.T) {
	t.Parallel()
	store, retained, selected := retainedFixture(t)
	var inspection lifecycle.View
	var bounded lifecycle.RunView
	if err := store.ReadLifecycle(context.Background(), "example", func(view lifecycle.View) error {
		inspection = view
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RunLifecycle(context.Background(), "example", func(view lifecycle.RunView) error {
		bounded = view
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, view := range []lifecycle.View{inspection, bounded} {
		for _, id := range []string{retained.Revision, selected.Revision} {
			_, err := view.Revision(context.Background(), id)
			refusedWith(t, err, "bounded lifecycle capability has closed")
		}
	}
}

type treeEntry struct {
	mode     uint32
	inode    uint64
	size     int64
	modified syscall.Timespec
	changed  syscall.Timespec
	link     string
	data     []byte
}

func storeTree(t *testing.T, root string) map[string]treeEntry {
	t.Helper()
	tree := map[string]treeEntry{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		stat := info.Sys().(*syscall.Stat_t)
		item := treeEntry{mode: stat.Mode, inode: stat.Ino, size: stat.Size, modified: stat.Mtim, changed: stat.Ctim}
		if info.Mode().IsRegular() {
			item.data, err = os.ReadFile(path)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			item.link, err = os.Readlink(path)
		}
		tree[path] = item
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestARevisionReadWritesNothing(t *testing.T) {
	t.Parallel()
	store, retained, selected := retainedFixture(t)
	before := storeTree(t, store.options.Root)
	for _, id := range []string{retained.Revision, selected.Revision, missingRevision, "bad"} {
		_, _ = readRevision(t, store, id)
	}
	if err := store.RunLifecycle(context.Background(), "example", func(view lifecycle.RunView) error {
		_, err := view.Revision(context.Background(), retained.Revision)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	after := storeTree(t, store.options.Root)
	if len(before) != len(after) {
		t.Fatalf("the store held %d entries before the reads and %d after", len(before), len(after))
	}
	for path, entry := range before {
		other, found := after[path]
		if !found || other.mode != entry.mode || other.inode != entry.inode || other.size != entry.size || other.modified != entry.modified || other.changed != entry.changed || other.link != entry.link || !bytes.Equal(other.data, entry.data) {
			t.Fatalf("a revision read changed %s", path)
		}
	}
}
