//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func prepareManifest(name, environment string, sources desiredstate.Sources) (manifest, map[string]desiredstate.SourceFile, error) {
	if len(sources.Roots) != 1 || !canonicalPath(sources.Roots[0]) || len(sources.Files) > desiredstate.MaxFiles {
		return manifest{}, nil, state("frozen input requires one bounded original directory")
	}
	m := manifest{Version: ManifestVersion, Context: name, InputDirectory: sources.Roots[0], EnvironmentDirectory: environment, Files: []frozenFile{}}
	files := make(map[string]desiredstate.SourceFile, len(sources.Files))
	minimumMetadataBytes := 0
	for _, file := range sources.Files {
		if !canonicalPath(file.Path()) || !beneath(m.InputDirectory, file.Path()) {
			return manifest{}, nil, state("frozen file path is outside its input directory")
		}
		relative, err := filepath.Rel(m.InputDirectory, file.Path())
		if err != nil {
			return manifest{}, nil, state("frozen file path cannot be represented")
		}
		minimumMetadataBytes += len(relative) + 64
		if minimumMetadataBytes > maxManifest {
			return manifest{}, nil, state("input manifest exceeds its encoding limit")
		}
		if _, duplicate := files[relative]; duplicate {
			return manifest{}, nil, state("frozen file is duplicated")
		}
		files[relative] = file
		m.Files = append(m.Files, frozenFile{Path: relative, Category: "yaml", Size: file.Size()})
	}
	slices.SortFunc(m.Files, func(a, b frozenFile) int {
		if a.Path < b.Path {
			return -1
		}
		if a.Path > b.Path {
			return 1
		}
		return 0
	})
	// Validate all lengths before copying any source bytes or creating a revision.
	m.Revision = "rev-" + strings.Repeat("0", 64)
	for i := range m.Files {
		m.Files[i].SHA256 = "0000000000000000000000000000000000000000000000000000000000000000"
	}
	if err := validateManifest(m, name, m.Revision, environment); err != nil {
		return manifest{}, nil, err
	}
	if !fitsJSON(reflect.ValueOf(m), maxManifest-1) {
		return manifest{}, nil, state("input manifest exceeds its encoding limit")
	}
	for i, file := range m.Files {
		data := files[file.Path].Bytes()
		m.Files[i].SHA256 = digest(data)
	}
	m.Revision = "rev-" + revisionContentOf(m)
	return m, files, nil
}

func (t *transaction) Publish(ctx context.Context, name, environment string, sources desiredstate.Sources, summary contexts.SelectionSummary) (string, error) {
	if err := t.writable(ctx); err != nil {
		return "", err
	}
	if err := t.checkControllerRecovery(ctx, name); err != nil {
		return "", err
	}
	if err := t.checkControllerPublication(ctx, name); err != nil {
		return "", err
	}
	dir, held := t.leases[name]
	if !held {
		return "", state("input publication requires the context mutation lease")
	}
	prior, err := t.record(name)
	if err != nil {
		return "", err
	}
	if err := verifyReservation(ctx, dir, prior); err != nil {
		return "", err
	}
	t.store.admitCommand(ctx, dir, prior)
	if err := t.checkSelectionCapacity(ctx, dir, prior); err != nil {
		return "", err
	}
	m, files, err := prepareManifest(name, environment, sources)
	if err != nil {
		return "", err
	}
	if beneath(m.InputDirectory, t.root.Path) || beneath(environment, t.root.Path) {
		return "", state("state root overlaps frozen input")
	}
	input, err := t.store.ensureDirectory(ctx, dir, "desired-state")
	if err != nil {
		return "", safeError(err)
	}
	defer input.File.Close()
	revisions, err := t.store.ensureDirectory(ctx, input, "revisions")
	if err != nil {
		return "", safeError(err)
	}
	defer revisions.File.Close()
	if err := t.collectStages(ctx, dir, revisions, name); err != nil {
		return "", err
	}
	names, err := revisionEntries(revisions, "rev-", "")
	if err != nil {
		return "", err
	}
	if slices.Contains(names, m.Revision) {
		recorded, damaged, err := t.reuseFrozenRevision(ctx, prior, m, revisions)
		if err == nil {
			t.rememberCandidate(name, m.Revision, environment, recorded, summary)
			return m.Revision, nil
		}
		if !damaged {
			return "", err
		}
		if m.Revision == prior.Revision {
			return "", damagedSelection(prior)
		}
		if err := t.setAside(ctx, dir, revisions, m.Revision, name); err != nil {
			return "", err
		}
		names = slices.DeleteFunc(names, func(entry string) bool { return entry == m.Revision })
	}
	if len(names) == maxRevisions {
		// An interrupted collection may have left the revision bound full.
		// Establish its existing selection durably before reclaiming
		// unselected input; a failed sync must preserve every revision.
		if err := t.syncIntent(ctx); err != nil {
			return "", err
		}
		if err := t.collectRevisions(ctx, name); err != nil {
			return "", err
		}
		names, err = revisionEntries(revisions, "rev-", "")
		if err != nil {
			return "", err
		}
		if len(names) == maxRevisions {
			return "", contexts.StateErrorWithRemediation("retained revision count exceeds its limit",
				"every retained revision is selected or named by a retained operation record, or those records cannot be read; inspect bootwright status --context "+name+" --history, take back what the context owns with bootwright destroy --context "+name+", then delete it with bootwright context delete --name "+name+" --purge")
		}
	}
	if err := t.store.freezeRevision(ctx, revisions, m, files); err != nil {
		return "", err
	}
	t.rememberCandidate(name, m.Revision, environment, environment, summary)
	return m.Revision, nil
}

func (t *transaction) rememberCandidate(name, revision, requested, recorded string, summary contexts.SelectionSummary) {
	if t.candidateSelections == nil {
		t.candidateSelections = make(map[string]candidateSelection)
	}
	t.candidateSelections[name] = candidateSelection{revision: revision, summary: summary,
		requestedEnvironment: requested, recordedEnvironment: recorded}
}

func (t *transaction) reuseFrozenRevision(ctx context.Context, record contexts.Record, candidate manifest, revisions *directory) (string, bool, error) {
	var m manifest
	var held *directory
	var close func()
	var err error
	if candidate.Revision == record.Revision {
		// The current registry is the independent provenance anchor. A
		// matching content address cannot repair disagreement with it.
		m, held, close, err = openManifest(ctx, t.root, record)
	} else {
		m, held, close, err = openRetainedManifest(ctx, t.root, record, candidate.Revision)
	}
	defer close()
	if err != nil {
		return "", ctx.Err() == nil, safeError(err)
	}
	if !heldContext(held, record) {
		return "", false, state("context directory was replaced")
	}
	if err := verifyFrozen(ctx, m, held, nil); err != nil {
		return "", ctx.Err() == nil, err
	}
	// The final rename can survive a process killed before the parent sync.
	// Prove the content and establish durable visibility before selecting it.
	if err := t.store.syncDirectory(ctx, revisions); err != nil {
		return "", false, err
	}
	return m.EnvironmentDirectory, false, nil
}

func damagedSelection(record contexts.Record) error {
	return contexts.StateErrorWithRemediation(
		fmt.Sprintf("the selected input revision %s of context %s is damaged: its files no longer prove its address", record.Revision, record.Name),
		"import files that differ from it with bootwright context update --name "+record.Name+" --input-dir <dir>, which selects a new revision; Bootwright never reselects a damaged revision")
}

func (t *transaction) setAside(ctx context.Context, owner, revisions *directory, revision, id string) error {
	stage, err := t.store.candidate(revisionStagePrefix)
	if err != nil {
		return err
	}
	if err := t.store.checkpoint(ctx, checkpointBeforeRevisionSetAside); err != nil {
		return err
	}
	if err := t.verifyRevisionCollection(ctx, owner, id); err != nil {
		return err
	}
	if err := renameNoReplaceAt(revisions, revision, stage); err != nil {
		return safeError(err)
	}
	if err := t.store.syncDirectory(ctx, revisions); err != nil {
		return err
	}
	return t.collectRevision(ctx, owner, revisions, stage, id)
}

func (s *Store) freezeRevision(ctx context.Context, revisions *directory, m manifest, files map[string]desiredstate.SourceFile) error {
	// An interrupted stage is never reused; it holds a revision slot until collected.
	for range 16 {
		stage, err := s.candidate(revisionStagePrefix)
		if err != nil {
			return err
		}
		fresh, err := s.newDirectory(ctx, revisions, stage)
		if errors.Is(err, syscall.EEXIST) {
			continue
		}
		if err != nil {
			return safeError(err)
		}
		for index, file := range m.Files {
			if err = s.writeExclusive(ctx, fresh, blobName(index), files[file.Path].Bytes()); err != nil {
				break
			}
		}
		if err == nil {
			var data []byte
			data, err = encodeRecord(m, maxManifest)
			if err == nil {
				err = s.writeExclusive(ctx, fresh, manifestName, data)
			}
			if err == nil {
				err = s.writeExclusive(ctx, fresh, manifestSealName, []byte(digest(data)+"\n"))
			}
		}
		if err == nil {
			err = s.syncDirectory(ctx, fresh)
		}
		if err == nil {
			err = s.checkpoint(ctx, checkpointBeforeRevisionRename)
		}
		if err == nil {
			err = fresh.Verify()
		}
		if err == nil {
			err = renameNoReplaceAt(revisions, stage, m.Revision)
		}
		if err != nil {
			s.discardRevision(ctx, revisions, fresh, stage)
			fresh.File.Close()
			return safeError(err)
		}
		defer fresh.File.Close()
		if err := s.checkpoint(ctx, checkpointAfterRevisionRename); err != nil {
			return err
		}
		// The rename changes ctime. Tie the published entry to the
		// post-rename metadata of the still-held directory.
		expected, err := kernel.StatHandle(fresh.File)
		if err != nil || !kernel.SameIdentity(expected, fresh.Identity) {
			return state("the staged revision directory changed during publication")
		}
		published, err := kernel.OpenDirectory(revisions, m.Revision)
		if err != nil {
			return safeError(err)
		}
		defer published.File.Close()
		if !kernel.SameFile(expected, published.Identity) {
			return state("the published revision directory changed")
		}
		if err := verifyFrozen(ctx, m, published, nil); err != nil {
			return safeError(err)
		}
		// Do not remove a visible final name if durability is uncertain. A
		// retry independently verifies the immutable content before reuse.
		return s.syncDirectory(ctx, revisions)
	}
	return state("input revision reservation exhausted its collision limit")
}

func (s *Store) discardRevision(ctx context.Context, revisions, fresh *directory, revision string) {
	ctx = context.WithoutCancel(ctx)
	remaining := desiredstate.MaxFiles + 2
	if s.walkContextTree(ctx, fresh, "desired-state/revisions/"+revision, removeContextTree, &remaining) != nil {
		return
	}
	if unlinkVerified(revisions, revision, fresh.Identity, true) == nil {
		_ = s.syncDirectory(ctx, revisions)
	}
}

// Unchanged compares content addresses after the selected revision verifies every blob.
func (t *transaction) Unchanged(ctx context.Context, name, environment string, sources desiredstate.Sources) (bool, error) {
	if err := t.available(ctx); err != nil {
		return false, err
	}
	if err := t.undamaged(name); err != nil {
		return false, err
	}
	record, err := t.record(name)
	if err != nil || record.Revision == "" {
		return false, err
	}
	candidate, _, err := prepareManifest(name, environment, sources)
	if err != nil {
		return false, err
	}
	if candidate.Revision != record.Revision {
		return false, nil
	}
	selected, dir, close, err := openManifest(ctx, t.root, record)
	defer close()
	if err == nil {
		err = verifyFrozen(ctx, selected, dir, nil)
	}
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, damagedSelection(record)
	}
	if !t.shared && record.SelectionSequence > 0 {
		if err := t.syncIntent(ctx); err != nil {
			return false, err
		}
	}
	return true, nil
}

// openManifest returns a complete, verified immutable manifest and owned
// handles; close must be called even when later validation fails.
func openManifest(ctx context.Context, root *directory, record contexts.Record) (manifest, *directory, func(), error) {
	return openManifestBounded(ctx, root, record, maxManifest)
}

func openManifestBounded(ctx context.Context, root *directory, record contexts.Record, maximum int) (manifest, *directory, func(), error) {
	m, dir, close, err := readManifestAt(ctx, root, record.Name, record.Revision, maximum)
	if err != nil {
		return manifest{}, nil, func() {}, err
	}
	if err := admitManifest(m, root, record.Name, record.Revision, record.EnvironmentDirectory); err != nil {
		close()
		return manifest{}, nil, func() {}, err
	}
	return m, dir, close, nil
}

func openRetainedManifest(ctx context.Context, root *directory, record contexts.Record, revision string) (manifest, *directory, func(), error) {
	m, dir, close, err := readManifestAt(ctx, root, record.Name, revision, maxManifest)
	if err != nil {
		return manifest{}, nil, func() {}, err
	}
	if err := admitManifest(m, root, record.Name, revision, m.EnvironmentDirectory); err != nil {
		close()
		return manifest{}, nil, func() {}, err
	}
	return m, dir, close, nil
}

func admitManifest(m manifest, root *directory, name, revision, environment string) error {
	if err := validateManifest(m, name, revision, environment); err != nil {
		return err
	}
	if "rev-"+revisionContentOf(m) != revision {
		return state("input manifest content does not match its revision address")
	}
	if beneath(m.InputDirectory, root.Path) || beneath(m.EnvironmentDirectory, root.Path) {
		return state("persisted input overlaps runtime state")
	}
	return nil
}

func readManifestAt(ctx context.Context, root *directory, name, revision string, maximum int) (manifest, *directory, func(), error) {
	owned := []*directory{}
	close := func() {
		for i := len(owned) - 1; i >= 0; i-- {
			owned[i].File.Close()
		}
	}
	parent := root
	for _, component := range []string{"contexts", name, "desired-state", "revisions", revision} {
		next, err := kernel.OpenDirectory(parent, component)
		if err != nil {
			close()
			return manifest{}, nil, func() {}, state("referenced input revision is missing or unsafe")
		}
		owned = append(owned, next)
		parent = next
	}
	data, err := readBounded(ctx, parent, manifestName, min(maximum, maxManifest), true)
	if err != nil {
		close()
		return manifest{}, nil, func() {}, state("referenced input manifest is missing or unsafe")
	}
	var m manifest
	if err := decodeRecord(data, maxManifest, &m); err != nil {
		close()
		return manifest{}, nil, func() {}, err
	}
	seal, err := readBounded(ctx, parent, manifestSealName, manifestSealSize, true)
	if err != nil || !bytes.Equal(seal, []byte(digest(data)+"\n")) {
		close()
		return manifest{}, nil, func() {}, state("the input manifest differs from its recorded publication")
	}
	return m, parent, close, nil
}

func readSnapshot(ctx context.Context, root *directory, record contexts.Record) (desiredstate.Sources, error) {
	m, dir, close, err := openManifest(ctx, root, record)
	if err != nil {
		return desiredstate.Sources{}, err
	}
	defer close()
	return readFrozen(ctx, m, dir)
}

func readRetainedSnapshot(ctx context.Context, root *directory, record contexts.Record, revision string) (desiredstate.Sources, error) {
	if !revisionIdentifier(revision) {
		return desiredstate.Sources{}, state("the input revision identity is invalid")
	}
	m, dir, close, err := openRetainedManifest(ctx, root, record, revision)
	if err != nil {
		return desiredstate.Sources{}, err
	}
	defer close()
	if !heldContext(dir, record) {
		return desiredstate.Sources{}, state("context directory was replaced")
	}
	return readFrozen(ctx, m, dir)
}

func heldContext(revision *directory, record contexts.Record) bool {
	held := revision
	for range 3 {
		if held.Parent == nil {
			return false
		}
		held = held.Parent
	}
	return record.DirectoryInode == 0 || recordedDirectory(held, record.DirectoryInode, record.DirectoryBirth)
}

func readFrozen(ctx context.Context, m manifest, dir *directory) (desiredstate.Sources, error) {
	result := desiredstate.Sources{Roots: []string{m.InputDirectory}, Files: []desiredstate.SourceFile{}}
	err := verifyFrozen(ctx, m, dir, func(file frozenFile, data []byte) {
		result.Files = append(result.Files, desiredstate.NewSourceFile(filepath.Join(m.InputDirectory, file.Path), data))
	})
	if err != nil {
		return desiredstate.Sources{}, err
	}
	return result, nil
}

func verifyFrozen(ctx context.Context, m manifest, dir *directory, yaml func(frozenFile, []byte)) error {
	for index, file := range m.Files {
		data, err := readBounded(ctx, dir, blobName(index), file.Size, true)
		if err != nil {
			return err
		}
		if len(data) != file.Size || digest(data) != file.SHA256 {
			return state("frozen input length, digest or encoding is inconsistent")
		}
		if yaml != nil && file.Category == "yaml" {
			yaml(file, data)
		}
	}
	return dir.Verify()
}
