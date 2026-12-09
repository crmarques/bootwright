//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const (
	maxOperationSegments = 6
	maxOperationEntries  = operationstore.MaxEntries
	maxOperationBytes    = operationstore.MaxBytes
	maxOperationRecord   = 1 << 20
	maxOperationLog      = 8 << 20
)

// safeOperationName admits only names this area itself can create. Every path
// component is checked before it is used to open anything, so a stored record
// can never widen the tree it lives in.
func safeOperationName(name string) bool {
	if len(name) == 0 || len(name) > 128 || name == "." || name == ".." {
		return false
	}
	if name[0] == '.' || name[0] == '-' || name[len(name)-1] == '.' {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_') {
			return false
		}
	}
	return strings.Count(name, ".") <= 1
}

// unsafeEntry names the entry that would not open as this store's own and the
// answer that refused it. Without the path, one foreign entry anywhere refuses
// every later operation and names nothing; without the cause, a transient
// answer and a foreign entry read identically.
func unsafeEntry(parent *directory, name string, cause error) error {
	message := "lifecycle operation entry is not this store's own: " + storeEntry(parent, name)
	if text := causeText(cause); text != "" {
		message += ": " + text
	}
	return state(message)
}

// storeEntry names an entry relative to the state root, which is how every
// refusal names one, by the held handles' own names rather than the root's
// location on the host.
func storeEntry(dir *directory, name string) string {
	parts := []string{name}
	for current := dir; current != nil && current.Parent != nil; current = current.Parent {
		parts = append(parts, current.Name)
	}
	slices.Reverse(parts)
	return path.Join(parts...)
}

// causeText renders why an entry was refused. A refusal this area raised is a
// diagnostic whose Error is a fixed placeholder, so its message carries the
// reason.
func causeText(cause error) string {
	if cause == nil {
		return ""
	}
	reported := diagnostics.Of(cause)
	if len(reported) == 0 {
		return cause.Error()
	}
	messages := make([]string, 0, len(reported))
	for _, diagnostic := range reported {
		messages = append(messages, diagnostic.Message)
	}
	return strings.Join(messages, "; ")
}

// entryConfirmations bounds how often an entry that will not resolve is re-read
// before it is called foreign.
const entryConfirmations = 3

// resolveEntry reads one listed entry, separating an entry this area does not
// own from one a concurrent publication moved while the walk read the
// directory. Every publication stages a pending name beside its target and
// renames it away while another write may be measuring the whole subtree, so a
// refusal is evidence about the entry only once it reproduces.
func (a *operationArea) resolveEntry(ctx context.Context, dir *directory, name string) (syscall.Stat_t, bool, error) {
	var stat syscall.Stat_t
	for attempt := 0; ; attempt++ {
		child, err := kernel.OpenRelative(dir, name, kernel.PathHandle, 0)
		if err == nil {
			stat, err = kernel.StatHandle(child)
			child.Close()
			if err == nil {
				return stat, true, nil
			}
		}
		if errors.Is(err, syscall.ENOENT) {
			return stat, false, nil
		}
		if attempt == entryConfirmations {
			return stat, false, err
		}
		time.Sleep(time.Millisecond << attempt)
		if err := a.store.checkpoint(ctx, checkpointConfirmOperationEntry); err != nil {
			return stat, false, err
		}
	}
}

// confirmDirectory opens a listed entry as this area's own directory under the
// same confirmation.
func (a *operationArea) confirmDirectory(ctx context.Context, parent *directory, name string) (*directory, error) {
	for attempt := 0; ; attempt++ {
		nested, err := kernel.OpenDirectory(parent, name)
		if err == nil || errors.Is(err, syscall.ENOENT) || attempt == entryConfirmations {
			return nested, err
		}
		time.Sleep(time.Millisecond << attempt)
		if err := a.store.checkpoint(ctx, checkpointConfirmOperationEntry); err != nil {
			return nil, err
		}
	}
}

func operationPath(target string, minimum int) ([]string, error) {
	if target == "" {
		if minimum > 0 {
			return nil, state("lifecycle operation path is empty")
		}
		return nil, nil
	}
	parts := strings.Split(target, "/")
	if len(parts) < minimum || len(parts) > maxOperationSegments {
		return nil, state("lifecycle operation path exceeds its depth bounds")
	}
	for _, part := range parts {
		// A record named as a stage would be removed by the next lease's
		// collection, so no area creates one.
		if !safeOperationName(part) || stageName(part, true) {
			return nil, state("lifecycle operation path component is unsafe")
		}
	}
	return parts, nil
}

// operationArea confines every effect to one context's operations subtree. It
// is valid only while its owning callback holds the root lock and the context
// lease, and it never interprets the records it publishes.
type operationArea struct {
	store *Store
	// subtree is the one directory of the context's state this area may reach:
	// the operation records a registered lifecycle operation owns, or the runs
	// a bounded operation retains beside them. Neither area can name the other.
	subtree  string
	context  *directory
	name     string
	owner    string
	active   func() bool
	readOnly bool
	// The journal keeps one proved directory locked for its whole callback.
	// A read that observed no directory must remain empty for its callback.
	heldRoot    *directory
	missingRoot bool
	// cached is set by a constructor whose area is its subtree's only writer
	// for as long as it lives: a lifecycle transaction's operation area, under
	// the exclusive root lock and the context lease, and an SSH-trust
	// mutation's area, under the exclusive root lock. Such an area measures its
	// subtree once and then counts its own writes. A bounded run's area never
	// caches, because every run of its context writes beside it under the
	// shared lock.
	cached  bool
	measure operationMeasure
	// logged places the subtree under the context's directory of the log
	// root, which no area bound measures.
	logged bool
}

func (a *operationArea) ContextOwnershipID() string { return a.owner }

// operationMeasure is what a caching area last measured of its subtree, and
// which measurement that was. A write that succeeds counts its own change into
// the measurement it was admitted against. A write that fails may still have
// landed, and one a later measurement overlapped may already be in it, so
// either discards the measurement and the next write measures again. The
// mutex is held because an attempt's adapter output flushes beside the
// engine's own writes.
type operationMeasure struct {
	mutex      sync.Mutex
	valid      bool
	generation uint64
	entries    int
	bytes      int64
}

// generation names the measurement a write that calls no capacity check is
// counted into.
func (a *operationArea) generation() uint64 {
	if !a.cached {
		return 0
	}
	a.measure.mutex.Lock()
	defer a.measure.mutex.Unlock()
	return a.measure.generation
}

// settle counts one successful write's change into the measurement it was
// admitted against, or discards the measurement another one replaced since.
func (a *operationArea) settle(generation uint64, entries int, bytes int64) {
	if !a.cached {
		return
	}
	a.measure.mutex.Lock()
	defer a.measure.mutex.Unlock()
	if generation != a.measure.generation {
		a.measure.valid = false
		return
	}
	if a.measure.valid {
		a.measure.entries += entries
		a.measure.bytes += bytes
	}
}

// forget discards the measurement after a write that failed, because a failed
// publication may have landed.
func (a *operationArea) forget(err error) {
	if err == nil || !a.cached {
		return
	}
	a.measure.mutex.Lock()
	defer a.measure.mutex.Unlock()
	a.measure.valid = false
}

// newDirectory creates one directory of this subtree and counts it as an
// entry, so it needs that entry free.
func (a *operationArea) newDirectory(ctx context.Context, parent *directory, name string) (*directory, error) {
	generation, err := a.capacity(ctx, 1, 0)
	if err != nil {
		return nil, err
	}
	child, err := a.store.newDirectory(ctx, parent, name)
	if err != nil {
		a.forget(err)
		return nil, err
	}
	a.settle(generation, 1, 0)
	return child, nil
}

func (a *operationArea) child(ctx context.Context, parent *directory, name string, create bool) (*directory, error) {
	if !create {
		return kernel.OpenDirectory(parent, name)
	}
	return a.store.durableDirectory(ctx, parent, name, a.newDirectory)
}

// storage names this area's subtree in a refusal at its bounds, since two
// areas share them.
func (a *operationArea) storage() string {
	switch a.subtree {
	case trustSubtree:
		return "SSH trust storage"
	case journalSubtree:
		return "context journal storage"
	default:
		return "lifecycle operation storage"
	}
}

// Location names this area's subtree on the host. It is built for a human to
// read, never opened through: every access still descends from the held,
// verified handles above.
func (a *operationArea) Location() string {
	if a.name == "" || a.subtree == "" {
		return ""
	}
	if a.logged {
		logs, err := a.store.logsPath()
		if err != nil {
			return ""
		}
		return filepath.Join(logs, logContexts, a.name, a.subtree)
	}
	root, err := a.store.rootPath()
	if err != nil {
		return ""
	}
	return filepath.Join(root, "contexts", a.name, "state", a.subtree)
}

// Reference names the same subtree relative to the root it lies under, the
// form a structured result names a log in.
func (a *operationArea) Reference() string {
	if a.name == "" || a.subtree == "" {
		return ""
	}
	if a.logged {
		return path.Join(logContexts, a.name, a.subtree)
	}
	return path.Join("contexts", a.name, "state", a.subtree)
}

func (a *operationArea) available(ctx context.Context, mutation bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.active == nil || !a.active() {
		return state("the lifecycle operation capability has closed")
	}
	if mutation && a.readOnly {
		return state("read-only lifecycle access refuses mutation")
	}
	return a.context.Verify()
}

// root opens this area's own subtree, creating it only for a mutation. A read
// never repairs or initializes state.
func (a *operationArea) root(ctx context.Context, create bool) (*directory, func(), error) {
	if a.heldRoot != nil {
		if err := a.heldRoot.Verify(); err != nil {
			return nil, nil, err
		}
		return a.heldRoot, func() {}, nil
	}
	if a.missingRoot {
		return nil, nil, syscall.ENOENT
	}
	if !safeOperationName(a.subtree) {
		return nil, nil, state("lifecycle area subtree is unsafe")
	}
	if a.logged {
		return a.logRoot(ctx, create)
	}
	runtime, err := kernel.OpenDirectory(a.context, "state")
	if err != nil {
		return nil, nil, state("context state directory is unsafe")
	}
	var operations *directory
	if create {
		operations, err = a.store.ensureDirectory(ctx, runtime, a.subtree)
	} else {
		operations, err = kernel.OpenDirectory(runtime, a.subtree)
	}
	if err != nil {
		runtime.File.Close()
		if errors.Is(err, syscall.ENOENT) {
			return nil, nil, err
		}
		return nil, nil, state("lifecycle operations directory is unsafe")
	}
	return operations, func() { operations.File.Close(); runtime.File.Close() }, nil
}

// descend walks the validated components, returning the parent of the final
// component so every open uses a held, verified handle.
func (a *operationArea) descend(ctx context.Context, parts []string, create bool) (*directory, string, func(), error) {
	operations, closeRoot, err := a.root(ctx, create)
	if err != nil {
		return nil, "", nil, err
	}
	closers := []func(){closeRoot}
	release := func() {
		for index := len(closers) - 1; index >= 0; index-- {
			closers[index]()
		}
	}
	parent := operations
	for _, part := range parts[:max(len(parts)-1, 0)] {
		child, err := a.child(ctx, parent, part, create)
		if err != nil {
			release()
			if errors.Is(err, syscall.ENOENT) || atTheAreaBound(err) {
				return nil, "", nil, err
			}
			return nil, "", nil, unsafeEntry(parent, part, err)
		}
		closers = append(closers, func() { child.File.Close() })
		parent = child
	}
	name := ""
	if len(parts) != 0 {
		name = parts[len(parts)-1]
	}
	return parent, name, release, nil
}

func (a *operationArea) Read(ctx context.Context, target string, maximum int) ([]byte, bool, error) {
	if err := a.available(ctx, false); err != nil {
		return nil, false, err
	}
	parts, err := operationPath(target, 1)
	if err != nil {
		return nil, false, err
	}
	parent, name, release, err := a.descend(ctx, parts, false)
	if errors.Is(err, syscall.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer release()
	if maximum <= 0 || maximum > maxOperationLog {
		maximum = maxOperationLog
	}
	data, err := readBounded(ctx, parent, name, maximum, false)
	if errors.Is(err, syscall.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func (a *operationArea) Usage(ctx context.Context) (int, int64, error) {
	if err := a.available(ctx, false); err != nil {
		return 0, 0, err
	}
	entries, bytes, _, err := a.measured(ctx)
	if errors.Is(err, syscall.ENOENT) {
		return 0, 0, nil
	}
	return entries, bytes, err
}

func (a *operationArea) Entries(ctx context.Context, target string) ([]operationstore.Entry, error) {
	if err := a.available(ctx, false); err != nil {
		return nil, err
	}
	if a.subtree == journalSubtree {
		entries, err := a.journalEntries(ctx, target, false)
		if errors.Is(err, syscall.ENOENT) {
			return nil, nil
		}
		return entries, err
	}
	parts, err := operationPath(target, 0)
	if err != nil {
		return nil, err
	}
	parent, release, err := a.directory(ctx, parts, false)
	if errors.Is(err, syscall.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer release()
	names, err := kernel.DirectoryNames(parent, maxOperationEntries)
	if err != nil {
		return nil, state("lifecycle operation directory cannot be listed")
	}
	entries := make([]operationstore.Entry, 0, len(names))
	for _, name := range names {
		if !safeOperationName(name) {
			return nil, unsafeEntry(parent, name, errors.New("its name is not one this area creates"))
		}
		stat, present, err := a.resolveEntry(ctx, parent, name)
		if err != nil {
			return nil, unsafeEntry(parent, name, err)
		}
		if !present {
			continue
		}
		directory := stat.Mode&syscall.S_IFMT == syscall.S_IFDIR
		if !directory && stat.Mode&syscall.S_IFMT != syscall.S_IFREG {
			return nil, unsafeEntry(parent, name, errors.New("it is neither a regular file nor a directory"))
		}
		entries = append(entries, operationstore.Entry{Name: name, Directory: directory, Size: stat.Size,
			Modified: time.Unix(stat.Mtim.Sec, stat.Mtim.Nsec)})
	}
	slices.SortFunc(entries, func(x, y operationstore.Entry) int { return strings.Compare(x.Name, y.Name) })
	return entries, nil
}

// directory resolves a complete path to its own handle, unlike descend which
// stops at the parent of the final component.
func (a *operationArea) directory(ctx context.Context, parts []string, create bool) (*directory, func(), error) {
	operations, closeRoot, err := a.root(ctx, create)
	if err != nil {
		return nil, nil, err
	}
	closers := []func(){closeRoot}
	release := func() {
		for index := len(closers) - 1; index >= 0; index-- {
			closers[index]()
		}
	}
	parent := operations
	for _, part := range parts {
		child, err := a.child(ctx, parent, part, create)
		if err != nil {
			release()
			if errors.Is(err, syscall.ENOENT) || atTheAreaBound(err) {
				return nil, nil, err
			}
			return nil, nil, unsafeEntry(parent, part, err)
		}
		closers = append(closers, func() { child.File.Close() })
		parent = child
	}
	return parent, release, nil
}

func (a *operationArea) EnsureDirectory(ctx context.Context, target string) (err error) {
	defer func() { a.forget(err) }()
	if err := a.available(ctx, true); err != nil {
		return err
	}
	parts, err := operationPath(target, 0)
	if err != nil {
		return err
	}
	_, release, err := a.directory(ctx, parts, true)
	if err != nil {
		return err
	}
	release()
	return nil
}

// RemoveDirectory durably removes an empty directory. A record or a
// directory holding entries refuses.
func (a *operationArea) RemoveDirectory(ctx context.Context, target string) (err error) {
	defer func() { a.forget(err) }()
	if err := a.available(ctx, true); err != nil {
		return err
	}
	parts, err := operationPath(target, 1)
	if err != nil {
		return err
	}
	parent, name, release, err := a.descend(ctx, parts, false)
	if errors.Is(err, syscall.ENOENT) {
		return a.syncSurvivingParent(ctx, parts[:len(parts)-1])
	}
	if err != nil {
		return err
	}
	defer release()
	child, err := kernel.OpenDirectory(parent, name)
	if errors.Is(err, syscall.ENOENT) {
		return a.store.syncDirectory(ctx, parent)
	}
	if err != nil {
		return unsafeEntry(parent, name, err)
	}
	identity := child.Identity
	child.File.Close()
	generation := a.generation()
	if err := unlinkVerified(parent, name, identity, true); err != nil {
		return state("lifecycle operation directory could not be removed: " + storeEntry(parent, name))
	}
	if err := a.store.syncDirectory(ctx, parent); err != nil {
		return err
	}
	a.settle(generation, -1, 0)
	return nil
}

// RemoveRecord unlinks one record of this subtree only while it is the same
// file that held exactly expected when read, and syncs its parent. A directory
// or any other entry refuses as a read does, and a record already absent is
// left so.
func (a *operationArea) RemoveRecord(ctx context.Context, target string, expected []byte) (err error) {
	defer func() { a.forget(err) }()
	if err := a.available(ctx, true); err != nil {
		return err
	}
	parts, err := operationPath(target, 1)
	if err != nil {
		return err
	}
	parent, name, release, err := a.descend(ctx, parts, false)
	if errors.Is(err, syscall.ENOENT) {
		return a.syncSurvivingParent(ctx, parts[:len(parts)-1])
	}
	if err != nil {
		return err
	}
	defer release()
	current, identity, err := readBoundedIdentity(ctx, parent, name, maxOperationLog, false)
	if errors.Is(err, syscall.ENOENT) {
		return a.store.syncDirectory(ctx, parent)
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(current, expected) {
		return state("lifecycle operation record changed before its removal: " + storeEntry(parent, name))
	}
	generation := a.generation()
	if err := unlinkVerified(parent, name, identity, false); err != nil {
		return state("lifecycle operation record could not be removed: " + storeEntry(parent, name))
	}
	if err := a.store.syncDirectory(ctx, parent); err != nil {
		return err
	}
	a.settle(generation, -1, -int64(len(current)))
	return nil
}

// Commit an unlink that was visible to a retry after a failed directory sync.
func (a *operationArea) syncSurvivingParent(ctx context.Context, parts []string) error {
	for {
		parent, release, err := a.directory(ctx, parts, false)
		if !errors.Is(err, syscall.ENOENT) {
			if err != nil {
				return err
			}
			defer release()
			return a.store.syncDirectory(ctx, parent)
		}
		if len(parts) == 0 {
			// A caller of Area cannot remove the area root.
			return nil
		}
		parts = parts[:len(parts)-1]
	}
}

func (a *operationArea) WriteExclusive(ctx context.Context, target string, data []byte) (err error) {
	defer func() { a.forget(err) }()
	if err := a.available(ctx, true); err != nil {
		return err
	}
	if len(data) > operationRecordLimit(target) {
		return state("lifecycle operation record exceeds its byte limit")
	}
	parts, err := operationPath(target, 1)
	if err != nil {
		return err
	}
	parent, name, release, err := a.descend(ctx, parts, true)
	if err != nil {
		return err
	}
	defer release()
	generation, err := a.capacity(ctx, 1, len(data))
	if err != nil {
		return err
	}
	if err := a.store.writeExclusiveAtomic(ctx, parent, name, data); err != nil {
		return err
	}
	a.settle(generation, 1, int64(len(data)))
	return nil
}

// Replace publishes atomically after proving the destination still holds
// exactly expected, so a concurrent or mistaken write is refused rather than
// silently overwritten. A nil expectation requires an absent destination.
func (a *operationArea) Replace(ctx context.Context, target string, data, expected []byte) (err error) {
	defer func() { a.forget(err) }()
	if err := a.available(ctx, true); err != nil {
		return err
	}
	if len(data) > operationRecordLimit(target) {
		return state("lifecycle operation record exceeds its byte limit")
	}
	parts, err := operationPath(target, 1)
	if err != nil {
		return err
	}
	parent, name, release, err := a.descend(ctx, parts, true)
	if err != nil {
		return err
	}
	defer release()
	added, grown := 0, max(len(data)-len(expected), 0)
	if expected == nil {
		added = 1
	}
	generation, err := a.capacity(ctx, added, grown)
	if err != nil {
		return err
	}
	if expected == nil {
		if err := a.store.writeExclusiveAtomic(ctx, parent, name, data); err != nil {
			return err
		}
		a.settle(generation, 1, int64(len(data)))
		return nil
	}
	_, err = a.store.publishStage(ctx, parent, name, data, stagedPublication{
		subject: "lifecycle record", suffix: ".json", replace: true, bound: operationRecordLimit(target),
		renameFailure: "lifecycle record could not be atomically published",
		prove: func(ctx context.Context) error {
			current, _, err := readBoundedIdentity(ctx, parent, name, operationRecordLimit(target), false)
			if err != nil || !bytes.Equal(current, expected) {
				return state("lifecycle record changed before publication")
			}
			return nil
		},
	}, checkpointBeforeOperationRename, checkpointAfterOperationRename)
	if err != nil {
		return err
	}
	a.settle(generation, 0, int64(len(data))-int64(len(expected)))
	return nil
}

// Append is the only non-atomic effect here: a log is troubleshooting material
// whose partial tail is acceptable, never operation evidence.
func (a *operationArea) Append(ctx context.Context, target string, data []byte) (err error) {
	defer func() { a.forget(err) }()
	if err := a.available(ctx, true); err != nil {
		return err
	}
	parts, err := operationPath(target, 1)
	if err != nil {
		return err
	}
	parent, name, release, err := a.descend(ctx, parts, true)
	if err != nil {
		return err
	}
	defer release()
	file, generation, created, err := a.openLog(ctx, parent, name, len(data))
	if err != nil {
		return err
	}
	defer file.Close()
	stat, err := kernel.StatHandle(file)
	if err != nil || !kernel.Private(stat, syscall.S_IFREG, parent.Identity.Uid, parent.Identity.Gid) || stat.Mode&0777 != 0600 {
		return state("private operation log is unsafe")
	}
	if stat.Size+int64(len(data)) > maxOperationLog {
		return state("private operation log exceeds its byte limit")
	}
	if _, err := file.Write(data); err != nil {
		return state("private operation log could not be written")
	}
	if err := a.store.syncHandle(file); err != nil {
		return state("private operation log durability could not be established")
	}
	if err := a.store.syncDirectory(ctx, parent); err != nil {
		return err
	}
	entries := 0
	if created {
		entries = 1
	}
	a.settle(generation, entries, int64(len(data)))
	return nil
}

// openLog opens a log for appending after admitting what the append adds:
// its bytes, and the one entry a log this call creates adds, so an append to a
// log that exists needs no entry free. It reports whether this call created
// the log, which a caching area counts as one more entry. A log another
// writer created first, after this call found none, is appended to as if it
// had existed, its entry already admitted.
func (a *operationArea) openLog(ctx context.Context, parent *directory, name string, size int) (*os.File, uint64, bool, error) {
	file, err := kernel.OpenRelative(parent, name, syscall.O_WRONLY|syscall.O_APPEND, 0)
	added := 0
	switch {
	case err == nil:
	case errors.Is(err, syscall.ENOENT):
		file, added = nil, 1
	default:
		return nil, 0, false, state("private operation log could not be opened")
	}
	generation, err := a.capacity(ctx, added, size)
	if err == nil {
		err = a.store.checkpoint(ctx, checkpointAppendOperationLog)
	}
	if err != nil {
		if file != nil {
			file.Close()
		}
		return nil, 0, false, err
	}
	if file != nil {
		return file, generation, false, nil
	}
	file, err = kernel.OpenRelative(parent, name, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_APPEND, 0600)
	created := err == nil
	if errors.Is(err, syscall.EEXIST) {
		file, err = kernel.OpenRelative(parent, name, syscall.O_WRONLY|syscall.O_APPEND, 0)
	}
	if err != nil {
		return nil, 0, false, state("private operation log could not be opened")
	}
	return file, generation, created, nil
}

// capacity bounds the subtree before an allocation, so a runaway operation
// cannot consume the store its own recovery evidence lives in. It admits the
// entries and bytes the write adds: a replacement of a record that exists and
// an append to a log that exists add no entry, so the area at its entry bound
// still completes the records and logs it holds, and only a write that
// creates an entry refuses there. It reports the measurement the write it
// admits counts its change into.
func (a *operationArea) capacity(ctx context.Context, added, additional int) (uint64, error) {
	if a.logged {
		return 0, nil
	}
	entries, bytes, generation, err := a.measured(ctx)
	if errors.Is(err, syscall.ENOENT) {
		return generation, nil
	}
	if err != nil {
		return generation, err
	}
	maxEntries, maxBytes := maxOperationEntries, int64(maxOperationBytes)
	if a.subtree == journalSubtree {
		maxEntries = operationstore.MaxJournalEntries
		maxBytes = int64(maxEntries) * operationstore.MaxJournalRecordBytes
	}
	if entries+added > maxEntries || bytes+int64(additional) > maxBytes {
		return generation, areaBound{state(a.storage() + " has reached its bounds")}
	}
	return generation, nil
}

// areaBound is capacity's refusal, which a walk that creates a directory
// reports as it is rather than as an entry it could not open.
type areaBound struct{ error }

func (b areaBound) Unwrap() error { return b.error }

func atTheAreaBound(err error) bool {
	var bound areaBound
	return errors.As(err, &bound)
}

// measured is the subtree's size: scanned for every write of an area that
// does not cache, and scanned once and then counted for one that does.
func (a *operationArea) measured(ctx context.Context) (int, int64, uint64, error) {
	if !a.cached {
		entries, bytes, err := a.measureSubtree(ctx)
		return entries, bytes, 0, err
	}
	a.measure.mutex.Lock()
	defer a.measure.mutex.Unlock()
	if a.measure.valid {
		return a.measure.entries, a.measure.bytes, a.measure.generation, nil
	}
	entries, bytes, err := a.measureSubtree(ctx)
	if err != nil {
		return 0, 0, a.measure.generation, err
	}
	a.measure.generation++
	a.measure.valid, a.measure.entries, a.measure.bytes = true, entries, bytes
	return entries, bytes, a.measure.generation, nil
}

func (a *operationArea) measureSubtree(ctx context.Context) (int, int64, error) {
	if a.subtree == journalSubtree {
		entries, err := a.journalEntries(ctx, "", true)
		var size int64
		for _, entry := range entries {
			size += entry.Size
		}
		return len(entries), size, err
	}
	operations, release, err := a.root(ctx, false)
	if err != nil {
		return 0, 0, err
	}
	defer release()
	return a.scan(ctx, operations, 0)
}

// scan measures the subtree, and one entry this store does not own refuses the
// write it measures for. Resolution is confirmed first, because a listed name
// legitimately moves under this walk.
func (a *operationArea) scan(ctx context.Context, dir *directory, depth int) (int, int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	if depth > maxOperationSegments {
		return 0, 0, state("lifecycle operation storage exceeds its depth bound")
	}
	names, err := kernel.DirectoryNames(dir, maxOperationEntries)
	if err != nil {
		return 0, 0, state("lifecycle operation storage cannot be measured")
	}
	entries, total := 0, int64(0)
	for _, name := range names {
		if err := a.store.checkpoint(ctx, checkpointMeasureOperationEntry); err != nil {
			return 0, 0, err
		}
		stat, present, err := a.resolveEntry(ctx, dir, name)
		if err != nil {
			return 0, 0, unsafeEntry(dir, name, err)
		}
		if !present {
			continue
		}
		entries++
		if stat.Mode&syscall.S_IFMT == syscall.S_IFDIR {
			nested, err := a.confirmDirectory(ctx, dir, name)
			if errors.Is(err, syscall.ENOENT) {
				entries--
				continue
			}
			if err != nil {
				return 0, 0, unsafeEntry(dir, name, err)
			}
			childEntries, childBytes, err := a.scan(ctx, nested, depth+1)
			nested.File.Close()
			if err != nil && vanished(dir, name) {
				entries--
				continue
			}
			if err != nil {
				return 0, 0, err
			}
			entries += childEntries
			total += childBytes
			continue
		}
		total += stat.Size
	}
	return entries, total, nil
}

// vanished reports whether a directory whose walk failed is gone from its name,
// as a run another run's retention removed under the shared lock is. Its walk
// failed only because it went, so it is absent, as a directory gone before the
// walk opened it is; one replaced at its name has not vanished and still
// refuses.
func vanished(parent *directory, name string) bool {
	entry, err := kernel.OpenRelative(parent, name, kernel.PathHandle, 0)
	if err == nil {
		entry.Close()
	}
	return errors.Is(err, syscall.ENOENT)
}

func operationRecordLimit(target string) int {
	if path.Base(target) == "plan.json" && strings.Count(target, "/") == 1 {
		return operationstore.MaxPlanBytes
	}
	if path.Base(target) == "status.json" && strings.Count(target, "/") == 1 {
		return operationstore.MaxOperationStatusBytes
	}
	return maxOperationRecord
}
