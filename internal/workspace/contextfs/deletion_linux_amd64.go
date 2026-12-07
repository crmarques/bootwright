//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

type contextTreeAction uint8

const (
	inspectContextTree contextTreeAction = iota
	removeContextTree
	syncContextTree
	previewContextTree
	maxContextEntries = maxSecretEntries + maxOperationEntries + maxRevisions*(desiredstate.MaxFiles+desiredstate.MaxMarkers+3) + 16 + contexts.MaxSelectionReceipts
)

// maxContextStateEntries bounds what one context's state directory may hold.
// It must admit every contextStateEntry below: a layout verification reading
// fewer would refuse every mutation once the last of them exists.
const maxContextStateEntries = 4

// contextStateEntry names everything one context's runtime state may hold: its
// reservation and mutation records, the operations a registered lifecycle
// operation owns, and the SSH host keys this context trusts.
func contextStateEntry(name string) bool {
	return name == "reservation.json" || name == "mutation.json" ||
		name == "operations" || name == trustSubtree
}

func contextStateDirectory(name string) bool {
	return name == "operations" || name == trustSubtree
}

// Context traversal accepts only the owned layout. It never follows a link or
// interprets a path supplied by desired state or secret material.
func contextEntryAllowed(path, name string, directory bool) bool {
	switch path {
	case "":
		return directory && (name == "state" || name == "desired-state" || name == "secrets") || !directory && name == "context.yaml"
	case "state":
		if !directory && stageName(name, false) {
			return true
		}
		if !contextStateEntry(name) {
			return false
		}
		return directory == contextStateDirectory(name)
	case "desired-state":
		return directory && (name == "revisions" || name == selectionHistoryDir)
	case "desired-state/" + selectionHistoryDir:
		return !directory && validSelectionFilename(name)
	case "desired-state/revisions":
		return directory && identifier(name, "rev-")
	case "secrets":
		_, err := secretPath(name, 1, 1)
		return err == nil
	}
	if strings.HasPrefix(path, "desired-state/revisions/") && strings.Count(path, "/") == 2 {
		if directory {
			return false
		}
		if name == "manifest.json" {
			return true
		}
		if len(name) != 9 || !strings.HasPrefix(name, "file-") {
			return false
		}
		for _, c := range name[5:] {
			if c < '0' || c > '9' {
				return false
			}
		}
		return true
	}
	if strings.HasPrefix(path, "secrets/") && strings.Count(path, "/") == 1 {
		_, err := secretPath(name, 1, 1)
		return !directory && err == nil
	}
	// The operations and trust areas own their own naming and bounds, so
	// deletion admits exactly what those areas were allowed to create. Without
	// this a context that ever ran one operation or trusted one host key can
	// never be deleted.
	for _, area := range []string{"state/operations", "state/" + trustSubtree} {
		if path == area || strings.HasPrefix(path, area+"/") {
			return safeOperationName(name)
		}
	}
	return false
}

func identifyingEntry(path string) string {
	switch path {
	case "":
		return "context.yaml"
	case "state":
		return "reservation.json"
	}
	return ""
}

func deletionOrder(path string, names []string) {
	last := identifyingEntry(path)
	slices.SortFunc(names, func(a, b string) int {
		if a == b {
			return 0
		}
		if a == last {
			return 1
		}
		if b == last {
			return -1
		}
		if path == "" {
			if a == "state" {
				return 1
			}
			if b == "state" {
				return -1
			}
		}
		return strings.Compare(a, b)
	})
}

func contextDirectoryLimit(path string) int {
	switch path {
	case "":
		return 4
	case "state":
		return maxContextStateEntries + maxContextStateStages
	case "desired-state":
		return 2
	case "desired-state/" + selectionHistoryDir:
		return contexts.MaxSelectionReceipts
	case "desired-state/revisions":
		return maxRevisions
	}
	if path == "secrets" || strings.HasPrefix(path, "secrets/") {
		return maxSecretEntries
	}
	for _, area := range []string{"state/operations", "state/" + trustSubtree} {
		if path == area || strings.HasPrefix(path, area+"/") {
			return maxOperationEntries
		}
	}
	return desiredstate.MaxFiles + desiredstate.MaxMarkers + 1
}

func (s *Store) walkContextTree(ctx context.Context, dir *directory, path string, action contextTreeAction, remaining *int) error {
	return s.walkContextTreeWithRemovalGuard(ctx, dir, path, action, remaining, nil)
}

func (s *Store) walkContextTreeWithRemovalGuard(ctx context.Context, dir *directory, path string, action contextTreeAction, remaining *int, beforeRemove func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	names, err := kernel.DirectoryNames(dir, min(*remaining, contextDirectoryLimit(path)))
	if err != nil {
		return err
	}
	if path == "state" && len(names) > maxContextStateStages {
		stages := 0
		for _, name := range names {
			if stageName(name, false) {
				stages++
			}
		}
		if stages > maxContextStateStages {
			return state("context publication stages exceed their limit")
		}
	}
	*remaining -= len(names)
	if *remaining < 0 {
		return state("context traversal exceeds its bound")
	}
	deletionOrder(path, names)
	for index, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		file, err := kernel.OpenRelative(dir, name, kernel.PathHandle, 0)
		if err != nil {
			return unverifiedEntryRefusal(dir, name, "context traversal entry cannot be verified", storeCauseText(err), errors.Is(err, syscall.EXDEV))
		}
		identity, statErr := kernel.StatHandle(file)
		file.Close()
		kind := identity.Mode & syscall.S_IFMT
		if reason := unsafeEntryReason(dir, path, name, identity, statErr); reason != "" {
			return unverifiedEntryRefusal(dir, name, "context traversal contains unknown or unsafe state", reason, false)
		}
		if kind == syscall.S_IFDIR {
			if action != previewContextTree {
				if err := s.checkpoint(ctx, checkpointBeforeContextSubtree); err != nil {
					return err
				}
			}
			child, err := kernel.OpenDirectory(dir, name)
			if err != nil {
				return err
			}
			if !kernel.SameIdentity(identity, child.Identity) {
				child.File.Close()
				return state("context traversal directory was substituted")
			}
			next := name
			if path != "" {
				next = path + "/" + name
			}
			err = s.walkContextTreeWithRemovalGuard(ctx, child, next, action, remaining, beforeRemove)
			child.File.Close()
			if err != nil {
				return err
			}
		} else if action == syncContextTree {
			if err := s.syncVerifiedFile(ctx, dir, name, identity); err != nil {
				return err
			}
		}
		if action == removeContextTree {
			if index > 0 && name == identifyingEntry(path) {
				if err := s.syncDirectory(ctx, dir); err != nil {
					return err
				}
			}
			if err := s.checkpoint(ctx, checkpointBeforeContextUnlink); err != nil {
				return err
			}
			if beforeRemove != nil {
				if err := beforeRemove(ctx); err != nil {
					return err
				}
			}
			if err := unlinkMatching(dir, name, identity, kind == syscall.S_IFDIR); err != nil {
				return err
			}
		}
	}
	if action == syncContextTree || action == removeContextTree && len(names) > 0 {
		return s.syncDirectory(ctx, dir)
	}
	return dir.Verify()
}

func (s *Store) syncVerifiedFile(ctx context.Context, parent *directory, name string, expected syscall.Stat_t) error {
	file, err := kernel.OpenRelative(parent, name, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return state("context durability target cannot be verified")
	}
	defer file.Close()
	before, err := kernel.StatHandle(file)
	if err != nil || !kernel.SameFile(expected, before) {
		return state("context durability target was substituted")
	}
	if err := s.checkpoint(ctx, checkpointSyncContextFile); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return state("context file durability could not be established")
	}
	after, err := kernel.StatHandle(file)
	if err != nil || !kernel.SameFile(before, after) {
		return state("context durability target changed")
	}
	current, err := kernel.OpenRelative(parent, name, kernel.PathHandle, 0)
	if err != nil {
		return state("context durability target was replaced")
	}
	defer current.Close()
	actual, err := kernel.StatHandle(current)
	if err != nil || !kernel.SameFile(after, actual) {
		return state("context durability target was replaced")
	}
	return parent.Verify()
}

func unlinkVerified(parent *directory, name string, expected syscall.Stat_t, directory bool) error {
	if err := parent.Verify(); err != nil {
		return err
	}
	return unlinkMatching(parent, name, expected, directory)
}

func unlinkMatching(parent *directory, name string, expected syscall.Stat_t, directory bool) error {
	file, err := kernel.OpenRelative(parent, name, kernel.PathHandle, 0)
	if err != nil {
		return state("context deletion target cannot be verified")
	}
	actual, err := kernel.StatHandle(file)
	file.Close()
	if err != nil || !kernel.SameIdentity(expected, actual) || !directory && !kernel.SameFile(expected, actual) {
		return state("context deletion target was substituted")
	}
	if _, err := syscall.BytePtrFromString(name); err != nil {
		return err
	}
	if errno := unlinkAt(parent, name, directory); errno != 0 {
		return state("context deletion target could not be removed")
	}
	return nil
}

// unlinkAt removes one name beneath a held directory without following it: a
// directory only when it is empty and directory is set.
func unlinkAt(dir *directory, name string, directory bool) syscall.Errno {
	errno := errnoOf(nativefs.Unlink(int(dir.File.Fd()), name, directory))
	runtime.KeepAlive(dir.File)
	return errno
}

func (t *transaction) Delete(ctx context.Context, requested contexts.Record) error {
	if err := t.writable(ctx); err != nil {
		return err
	}
	if err := t.checkControllerRecovery(ctx, requested.Name); err != nil {
		return err
	}
	record, err := t.record(requested.Name)
	if err != nil {
		return err
	}
	if record != requested || record.Mode != contexts.Ready && record.Mode != contexts.Deleting && record.Mode != contexts.Initializing {
		return state("context deletion identity changed")
	}
	if record.Mode == contexts.Deleting {
		if err := t.syncIntent(ctx); err != nil {
			return err
		}
	}
	if t.detachContext && !record.DetachOnDelete {
		record.DetachOnDelete = true
		if err := t.markDeleting(ctx, record); err != nil {
			return err
		}
	}
	if record.Mode == contexts.Initializing {
		if err := t.collectInitializationStages(ctx, record); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return initializationDamage(record.Name, err)
		}
	}
	if !record.DetachOnDelete {
		if err := t.purgeContextDirectory(ctx, record); err != nil {
			return err
		}
	}
	registry := cloneRegistry(t.registry)
	if err := t.dropContextClaims(ctx, record.Name); err != nil {
		return err
	}
	if !record.DetachOnDelete {
		if err := t.store.removeContextLogs(ctx, record.Name); err != nil {
			return err
		}
	}
	registry.Contexts = slices.DeleteFunc(registry.Contexts, func(item contexts.Record) bool { return item.Name == record.Name })
	if err := t.save(ctx, registry); err != nil {
		return err
	}
	t.committed = true
	return nil
}

func (t *transaction) purgeContextDirectory(ctx context.Context, record contexts.Record) error {
	if record.Mode == contexts.Deleting {
		if err := t.proveDeletingDirectory(ctx, record); err != nil {
			return err
		}
	}
	dir, err := t.contextDirectory(ctx, record.Name)
	if errors.Is(err, syscall.ENOENT) {
		if record.Mode == contexts.Ready && t.lost[record.Name] {
			return t.abandonLostDirectory(ctx, record)
		}
		if record.Mode == contexts.Deleting || record.Mode == contexts.Initializing && record.DirectoryInode == 0 {
			return t.syncAbsentDirectory(ctx, record)
		}
	}
	if err != nil {
		return err
	}
	defer dir.File.Close()
	return t.removeContextDirectory(ctx, record, dir)
}

func (t *transaction) proveDeletingDirectory(ctx context.Context, record contexts.Record) error {
	dir, err := t.leaseContext(ctx, record.Name)
	if errors.Is(err, syscall.ENOENT) && t.container != nil && t.container.Verify() == nil &&
		absentWithin(t.container, record.Name) {
		return nil
	}
	if err != nil {
		return err
	}
	remaining := maxContextEntries
	if err := t.store.walkContextTree(ctx, dir, "", previewContextTree, &remaining); err != nil {
		return t.unprovedDeletion(ctx, record, err)
	}
	return nil
}

func (t *transaction) unprovedDeletion(ctx context.Context, record contexts.Record, cause error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if record.Name != t.deletionScope || record.Mode == contexts.Initializing || t.container == nil || t.container.Verify() != nil {
		return cause
	}
	t.detachContext = true
	message := "context " + record.Name + " cannot be purged safely at contexts/" + record.Name + ": " + storeCauseText(cause)
	return errors.Join(contexts.ErrUnprovedContextDirectory, contexts.UnsafeDeleteWithRemediation(message, detachRemediation(record.Name)))
}

// markDeleting durably records the deletion of a context before anything it
// holds is removed or dropped.
func (t *transaction) markDeleting(ctx context.Context, record contexts.Record) error {
	record.Mode = contexts.Deleting
	registry := cloneRegistry(t.registry)
	for i := range registry.Contexts {
		if registry.Contexts[i].Name == record.Name {
			registry.Contexts[i] = record
		}
	}
	return t.save(ctx, registry)
}

// syncAbsentDirectory accepts the directory of a recorded deletion, or of an
// initialization that never attributed one, as already removed, once the
// parent that no longer names it is durable.
func (t *transaction) syncAbsentDirectory(ctx context.Context, record contexts.Record) error {
	if t.container != nil {
		return t.store.syncDirectory(ctx, t.container)
	}
	if record.Mode != contexts.Initializing || record.DirectoryInode != 0 {
		return state("deleting context parent is missing")
	}
	return t.store.syncDirectory(ctx, t.root)
}

// abandonLostDirectory admits a ready context whose directory its deletion's
// MutationState found gone from the verified container, which only the orphan
// acknowledgement may delete. It proves the directory still absent under the
// container, records the deletion durably, and then accepts the directory as
// removed, as the retry of a recorded deletion whose directory is gone does.
func (t *transaction) abandonLostDirectory(ctx context.Context, record contexts.Record) error {
	if t.container == nil {
		return state("lost context parent is missing")
	}
	if err := t.container.Verify(); err != nil {
		return err
	}
	if !absentWithin(t.container, record.Name) {
		return state("lost context directory is no longer absent")
	}
	if err := t.markDeleting(ctx, record); err != nil {
		return err
	}
	return t.syncAbsentDirectory(ctx, record)
}

// removeContextDirectory removes a present context directory: it proves a
// ready context's lease and evidence, inspects the whole tree, records the
// deletion durably, drops what the controller record holds for the context,
// and removes the tree and then the directory.
func (t *transaction) removeContextDirectory(ctx context.Context, record contexts.Record, dir *directory) error {
	withoutReservation := record.Name == t.deletionScope && t.missingReservation != nil
	if err := proveDeletionOwner(ctx, dir, record, withoutReservation); err != nil {
		return err
	}
	if record.Mode != contexts.Initializing {
		held := t.leases[record.Name]
		if held == nil || !kernel.SameIdentity(dir.Identity, held.Identity) {
			return state("context deletion requires its mutation lease")
		}
	}
	if record.Mode == contexts.Ready || record.Mode == contexts.Initializing {
		if record.DirectoryInode == 0 {
			if record.Mode != contexts.Initializing {
				return state("context directory identity is missing")
			}
			if err := t.store.syncDirectory(ctx, t.container); err != nil {
				return err
			}
			birth, err := directoryBirthOf(dir)
			if err != nil {
				return err
			}
			record.DirectoryDevice, record.DirectoryInode = uint64(dir.Identity.Dev), dir.Identity.Ino
			record.DirectoryBirth = birth
		}
		if record.Mode == contexts.Ready {
			if _, err := t.CurrentOperation(ctx, record.Name); errors.Is(err, contexts.ErrForeignOperationEvidence) {
				return err
			}
			if !withoutReservation {
				current, err := readReadyMutation(ctx, dir)
				if err != nil || !bytes.Equal(current, t.evidence[record.Name]) {
					return state("context deletion evidence changed after the disposal check")
				}
			}
		}
		remaining := maxContextEntries
		if err := t.store.walkContextTree(ctx, dir, "", inspectContextTree, &remaining); err != nil {
			return deletionDamage(ctx, record.Name, err)
		}
		if err := t.markDeleting(ctx, record); err != nil {
			return err
		}
	}
	if err := t.dropContextClaims(ctx, record.Name); err != nil {
		return err
	}
	remaining := maxContextEntries
	if err := t.store.walkContextTreeWithRemovalGuard(ctx, dir, "", removeContextTree, &remaining, func(ctx context.Context) error { return t.checkControllerRecovery(ctx, record.Name) }); err != nil {
		return deletionDamage(ctx, record.Name, err)
	}
	if err := t.store.checkpoint(ctx, checkpointBeforeContextRmdir); err != nil {
		return err
	}
	if err := t.checkControllerRecovery(ctx, record.Name); err != nil {
		return err
	}
	if err := unlinkVerified(t.container, record.Name, dir.Identity, true); err != nil {
		return err
	}
	return t.store.syncDirectory(ctx, t.container)
}

func reservationMissing(err error) bool {
	var marker *reservationFailure
	return errors.As(err, &marker) && errors.Is(marker.cause, syscall.ENOENT)
}

func proveDeletionOwner(ctx context.Context, dir *directory, record contexts.Record, withoutReservation bool) error {
	err := verifyReservation(ctx, dir, record)
	if withoutReservation && !reservationMissing(err) {
		return state("context reservation changed after the disposal check")
	}
	if err == nil {
		return nil
	}
	if (record.Mode == contexts.Deleting || withoutReservation) && reservationMissing(err) {
		return nil
	}
	if record.Mode == contexts.Initializing {
		return initializationDamage(record.Name, err)
	}
	return deletionDamage(ctx, record.Name, err)
}

func absentWithin(parent *directory, name string) bool {
	file, err := kernel.OpenRelative(parent, name, kernel.PathHandle, 0)
	if file != nil {
		file.Close()
	}
	return errors.Is(err, syscall.ENOENT)
}

// deletionTransaction is the transaction of one context's deletion: it serves
// the registry, that context's mutation state and host reservations, and the
// deletion of its record. Every other capability, and any other context,
// refuses.
type deletionTransaction struct {
	tx   *transaction
	name string
}

var _ contexts.Transaction = (*deletionTransaction)(nil)

func (d *deletionTransaction) scoped(name string) error {
	if name != d.name {
		return state("this deletion transaction admits only context " + d.name)
	}
	return nil
}

func outsideDeletion() error {
	return state("a deletion transaction serves only the deletion of its context")
}

func (d *deletionTransaction) Registry() contexts.Registry { return d.tx.Registry() }

func (d *deletionTransaction) Reserve(context.Context, string, string, []byte) (contexts.Record, error) {
	return contexts.Record{}, outsideDeletion()
}

func (d *deletionTransaction) Configuration(context.Context, string) ([]byte, error) {
	return nil, outsideDeletion()
}

func (d *deletionTransaction) InitializeSecrets(context.Context, string, func(secretstore.Area) error) error {
	return outsideDeletion()
}

func (d *deletionTransaction) Publish(context.Context, string, string, desiredstate.Sources, contexts.SelectionSummary) (string, error) {
	return "", outsideDeletion()
}

func (d *deletionTransaction) SelectedInputs(context.Context, string) (desiredstate.Sources, error) {
	return desiredstate.Sources{}, outsideDeletion()
}

func (d *deletionTransaction) CheckControllerInput(context.Context, string, string) error {
	return outsideDeletion()
}

func (d *deletionTransaction) Unchanged(context.Context, string, string, desiredstate.Sources) (bool, error) {
	return false, outsideDeletion()
}

func (d *deletionTransaction) Commit(context.Context, contexts.Registry) error {
	return outsideDeletion()
}

func (d *deletionTransaction) HostReservations(ctx context.Context, name string) ([]string, error) {
	if err := d.scoped(name); err != nil {
		return nil, err
	}
	return d.tx.HostReservations(ctx, name)
}

func (d *deletionTransaction) ExclusiveHostReservations(ctx context.Context, name string) ([]string, error) {
	if err := d.scoped(name); err != nil {
		return nil, err
	}
	return d.tx.ExclusiveHostReservations(ctx, name)
}

func (d *deletionTransaction) InstallerWorkAreas(ctx context.Context, name string) ([]contexts.WorkArea, error) {
	if err := d.scoped(name); err != nil {
		return nil, err
	}
	return d.tx.InstallerWorkAreas(ctx, name)
}

func (d *deletionTransaction) Delete(ctx context.Context, record contexts.Record) error {
	if err := d.scoped(record.Name); err != nil {
		return err
	}
	return d.tx.Delete(ctx, record)
}

// MutationState takes the context's lease and reads its evidence. A context
// whose directory is gone from the verified container is lost: what it owned
// cannot be listed, so the refusal names the orphan acknowledgement, and Delete
// then admits it without a lease. A damaged reservation is named by context
// and entry.
func (d *deletionTransaction) MutationState(ctx context.Context, name string) ([]byte, error) {
	if err := d.scoped(name); err != nil {
		return nil, err
	}
	record, err := d.tx.record(name)
	if err != nil {
		return nil, err
	}
	if record.Mode == contexts.Deleting {
		return nil, d.tx.proveDeletingDirectory(ctx, record)
	}
	data, err := d.tx.MutationState(ctx, name)
	if err == nil {
		return data, nil
	}
	if canceled := ctx.Err(); canceled != nil {
		return nil, canceled
	}
	if !errors.Is(err, syscall.ENOENT) {
		return nil, reservationDamage(ctx, name, err)
	}
	return nil, d.tx.lostRefusal(ctx, name, err)
}

func (d *deletionTransaction) Remains(ctx context.Context, name string) (reconciliation.Remains, error) {
	if err := d.scoped(name); err != nil {
		return nil, err
	}
	return d.tx.Remains(ctx, name)
}

func (d *deletionTransaction) OperationIndex(ctx context.Context, name string) ([]byte, error) {
	if err := d.scoped(name); err != nil {
		return nil, err
	}
	return d.tx.OperationIndex(ctx, name)
}

func (d *deletionTransaction) OwnedObjects(ctx context.Context, name string) ([]contexts.OwnedObject, error) {
	if err := d.scoped(name); err != nil {
		return nil, err
	}
	return d.tx.OwnedObjects(ctx, name)
}

func (d *deletionTransaction) CurrentOperation(ctx context.Context, name string) (*contexts.CurrentOperation, error) {
	if err := d.scoped(name); err != nil {
		return nil, err
	}
	return d.tx.CurrentOperation(ctx, name)
}

// lostRefusal classifies a lease that found nothing: the contexts container
// gone, which only a restore resolves, or the context's own directory gone
// from a container that still verifies, which is recorded as lost.
func (t *transaction) lostRefusal(ctx context.Context, name string, err error) error {
	record, recordErr := t.record(name)
	if recordErr != nil || record.Mode != contexts.Ready {
		return err
	}
	if t.container == nil {
		if absentWithin(t.root, "contexts") {
			return contextDamage(ctx, name, "contexts", err, restoreStoreRemediation)
		}
		return err
	}
	if t.container.Verify() != nil || !absentWithin(t.container, name) {
		return err
	}
	if t.lost == nil {
		t.lost = map[string]bool{}
	}
	t.lost[name] = true
	return &lostContext{contexts.LostContext(name, "contexts/"+name, syscall.ENOENT.Error())}
}

// lostContext is the refusal of a ready context whose directory is gone,
// which the context service tells from every other refusal by
// contexts.ErrLostContext; it reports the context.unsafe-delete diagnostic.
type lostContext struct{ failure error }

func (e *lostContext) Error() string { return e.failure.Error() }

func (e *lostContext) Unwrap() error { return e.failure }

func (e *lostContext) Is(target error) bool { return target == contexts.ErrLostContext }

// unverifiedEntry is the walk's refusal of one entry it cannot verify as its
// context's own: the entry relative to the state root, why, and whether it is
// a mount or only on another device, which decide the exit a deletion names.
type unverifiedEntry struct {
	entry, reason string
	mount         bool
	otherDevice   bool
	failure       error
}

func (e *unverifiedEntry) Error() string { return e.failure.Error() }

func (e *unverifiedEntry) Unwrap() error { return e.failure }

func unverifiedEntryRefusal(dir *directory, name, prefix, reason string, crossed bool) error {
	entry := storeEntry(dir, name)
	message := prefix + ": " + entry
	if reason != "" {
		message += ": " + reason
	}
	return &unverifiedEntry{entry: entry, reason: reason, mount: crossed, otherDevice: !crossed && reason == foreignFilesystemReason, failure: state(message)}
}

// unsafeEntryReason is why the walk refuses one entry of a context's tree, or
// empty when it admits it: a kind other than a directory or regular file,
// another filesystem, a regular file with other links, another owner or mode,
// or a name outside the context's layout.
func unsafeEntryReason(dir *directory, path, name string, identity syscall.Stat_t, statErr error) string {
	kind := identity.Mode & syscall.S_IFMT
	switch {
	case statErr != nil:
		return "it cannot be read: " + storeCauseText(statErr)
	case kind != syscall.S_IFDIR && kind != syscall.S_IFREG:
		return "it is " + kernel.FileKind(identity.Mode)
	case identity.Dev != dir.Identity.Dev:
		return foreignFilesystemReason
	case kind == syscall.S_IFREG && identity.Nlink != 1:
		return "it is a regular file with " + strconv.FormatUint(uint64(identity.Nlink), 10) + " links"
	case !kernel.Private(identity, kind, dir.Identity.Uid, dir.Identity.Gid):
		return "it is " + kernel.FileKind(identity.Mode) + " owned by " + ownerText(identity.Uid, identity.Gid) + " with mode " + modeText(identity.Mode)
	case path == "state" && kind == syscall.S_IFREG && stageName(name, false) && identity.Size > maxRecord:
		return "it exceeds the publication stage size limit"
	case !contextEntryAllowed(path, name, kind == syscall.S_IFDIR):
		return "it is not part of a context's layout"
	}
	return ""
}

const foreignFilesystemReason = "it is on another filesystem than its context"

// deletionEntryRemediation names the exit of an entry the walk cannot verify:
// unmount a mount, never removing its contents, remove anything else by hand,
// then repeat the deletion.
func deletionEntryRemediation(name, entry string, mount, otherDevice bool) string {
	repeat := ", then repeat bootwright context delete --name " + name +
		" --purge, adding --allow-orphans when the deletion abandons what the context owns"
	if mount {
		return "unmount " + entry + " beneath the state root, which is on another filesystem whose contents are not the context's and must never be removed" + repeat
	}
	if otherDevice {
		return "unmount " + entry + " beneath the state root when it is a mount point, whose contents are not the context's and must never be removed, otherwise remove it, which this deletion never does because it is on another device than its context and cannot be verified as the context's own" + repeat
	}
	return "remove " + entry + " beneath the state root, which this deletion never removes because it cannot verify it as the context's own" + repeat
}

// deletionDamage names the context and the entry of a walk refusal with its
// exit; any other error passes unchanged.
func deletionDamage(ctx context.Context, name string, err error) error {
	var unverified *unverifiedEntry
	if !errors.As(err, &unverified) {
		return err
	}
	var cause error
	if unverified.reason != "" {
		cause = state(unverified.reason)
	}
	return contextDamage(ctx, name, unverified.entry, cause, deletionEntryRemediation(name, unverified.entry, unverified.mount, unverified.otherDevice))
}
