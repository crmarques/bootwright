//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

const (
	maxBundleEntries   = 32768
	maxBundleBytes     = 8 << 30
	maxBundleFileBytes = 1 << 30
	maxBundleDepth     = 32
)

// bundleStagePrefix names the private file a bundle write stages its bytes in,
// beside the final name it renames them to. The name is reserved: no bundle
// path may use it, and a stage is never bundle content.
const bundleStagePrefix = "pending-"

func bundleStageName(name string) bool { return identifier(name, bundleStagePrefix) }

func verifyControllerBundleReservations(ctx context.Context, owner *directory, reservations []controllerBundleReservation) error {
	parent, err := kernel.OpenDirectory(owner, toolAreasName)
	if errors.Is(err, syscall.ENOENT) {
		for _, reservation := range reservations {
			if reservation.DirectoryInode != 0 && reservation.Mode != retiringArea {
				return state("attributed controller bundles are missing")
			}
		}
		return nil
	}
	if err != nil {
		return err
	}
	defer parent.File.Close()
	names, err := kernel.DirectoryNames(parent, maxControllerBundles)
	if err != nil {
		return err
	}
	for _, name := range names {
		index := slices.IndexFunc(reservations, func(item controllerBundleReservation) bool { return item.ID == name })
		if index < 0 {
			return state("controller bundle directory is not reserved")
		}
		reservation := reservations[index]
		dir, err := kernel.OpenDirectory(parent, name)
		if err != nil {
			return err
		}
		matches := recordedDirectory(dir, reservation.DirectoryInode, reservation.DirectoryBirth)
		dir.File.Close()
		// A reserved entry records intent published before the directory was
		// created, so an unattributed directory is this store's own interrupted
		// attempt. Reading it is safe; only an attributed identity can be
		// contradicted by substitution.
		if !matches && reservation.Mode != "reserved" {
			return state("controller bundle directory is unattributable or replaced")
		}
	}
	for _, reservation := range reservations {
		if reservation.DirectoryInode != 0 && reservation.Mode != retiringArea && !slices.Contains(names, reservation.ID) {
			return state("attributed controller bundle is missing")
		}
	}
	return ctx.Err()
}

type controllerBundleArea struct {
	store        *Store
	root         *directory
	registry     contexts.Registry
	reservation  controllerBundleReservation
	dir          *directory
	owned        []*directory
	active       func() bool
	writeAllowed bool
	canWrite     func() bool
	sealed       func() bool
	guard        func(context.Context) error
	entries      int
	bytes        int64
	scanned      bool
}

func (a *controllerBundleArea) close() {
	for index := len(a.owned) - 1; index >= 0; index-- {
		a.owned[index].Close()
	}
	a.owned = nil
	a.dir = nil
}

func openControllerBundle(ctx context.Context, store *Store, root *directory, registry contexts.Registry, stored controllerStored, id string, active func() bool, writable bool, guard func(context.Context) error) (*controllerBundleArea, error) {
	if !validControllerDigest(id) {
		return nil, state("controller bundle identity is invalid")
	}
	index := slices.IndexFunc(stored.bundles, func(item controllerBundleReservation) bool { return item.ID == id })
	if index < 0 || stored.bundles[index].Mode == retiringArea {
		return nil, nil
	}
	if stored.bundles[index].DirectoryInode == 0 {
		return nil, controllerFailure("controller.identity", "required controller bundle is not attributable", "run bootwright install")
	}
	area := &controllerBundleArea{store: store, root: root, registry: registry, reservation: stored.bundles[index], active: active, writeAllowed: writable, guard: guard}
	owner, err := openControllerDirectory(root, registry)
	if err != nil {
		return nil, err
	}
	area.owned = append(area.owned, owner)
	parent, err := kernel.OpenDirectory(owner, toolAreasName)
	if err == nil {
		area.owned = append(area.owned, parent)
	}
	if err != nil {
		area.close()
		return nil, err
	}
	dir, err := kernel.OpenDirectory(parent, id)
	if err == nil {
		area.owned = append(area.owned, dir)
	}
	if err != nil {
		area.close()
		return nil, err
	}
	if writable {
		err = kernel.Lock(dir)
	} else {
		err = kernel.LockShared(dir)
	}
	if err != nil {
		area.close()
		return nil, err
	}
	area.dir = dir
	if err := area.available(ctx, false); err != nil {
		area.close()
		return nil, err
	}
	return area, nil
}

// openForPublication takes the exclusive directory lease on the same open
// description. A second descriptor would contend with this operation's own
// shared lease. The borrowed writer never closes the reader's descriptors or
// gives the previously issued read capability permission to publish.
func (a *controllerBundleArea) openForPublication(ctx context.Context) (*controllerBundleArea, error) {
	if err := a.available(ctx, false); err != nil {
		return nil, err
	}
	if err := kernel.Lock(a.dir); err != nil {
		// A failed flock conversion can drop the original shared lease.
		return nil, errors.Join(err, kernel.LockShared(a.dir))
	}
	return &controllerBundleArea{
		store: a.store, root: a.root, registry: a.registry, reservation: a.reservation, dir: a.dir,
		active: a.active, guard: a.guard, writeAllowed: true,
	}, nil
}

func (a *controllerBundleArea) available(ctx context.Context, write bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.dir == nil || a.active == nil || !a.active() || write && (!a.writeAllowed || a.canWrite == nil || !a.canWrite()) {
		return state("controller bundle capability is closed or read-only")
	}
	if a.guard != nil {
		if err := a.guard(ctx); err != nil {
			return err
		}
	}
	if err := a.dir.Verify(); err != nil {
		return err
	}
	if !recordedDirectory(a.dir, a.reservation.DirectoryInode, a.reservation.DirectoryBirth) {
		return state("controller bundle directory was replaced")
	}
	return nil
}

func bundleParts(path string) ([]string, error) {
	if path == "" || len(path) > maxPath || filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
		return nil, state("controller bundle path is invalid")
	}
	parts := strings.Split(path, "/")
	if len(parts) > maxBundleDepth {
		return nil, state("controller bundle path exceeds its depth bound")
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || len(part) > 255 || bundleStageName(part) {
			return nil, state("controller bundle path is invalid")
		}
		for _, c := range part {
			if c < 32 || c >= 127 {
				return nil, state("controller bundle path is not bounded ASCII")
			}
		}
	}
	return parts, nil
}

func (a *controllerBundleArea) parent(parts []string) (*directory, string, func(), error) {
	owned := []*directory{}
	close := func() {
		for index := len(owned) - 1; index >= 0; index-- {
			owned[index].File.Close()
		}
	}
	parent := a.dir
	for _, name := range parts[:len(parts)-1] {
		child, err := kernel.OpenDirectory(parent, name)
		if err != nil {
			close()
			return nil, "", func() {}, err
		}
		owned = append(owned, child)
		parent = child
	}
	return parent, parts[len(parts)-1], close, nil
}

func privateBundleFile(stat syscall.Stat_t, parent *directory) bool {
	if stat.Mode&07777 == 0700 {
		stat.Mode = stat.Mode&^07777 | 0600
	}
	return stat.Dev == parent.Identity.Dev && kernel.Private(stat, syscall.S_IFREG, parent.Identity.Uid, parent.Identity.Gid)
}

func (a *controllerBundleArea) Read(ctx context.Context, path string, maximum int) ([]byte, error) {
	var data []byte
	err := a.within(ctx, path, int64(maximum), func(file *os.File, size int64) (int64, error) {
		data = make([]byte, 0, int(size))
		buffer := make([]byte, min(32768, maximum+1))
		for len(data) <= maximum {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			n, readErr := file.Read(buffer[:min(len(buffer), maximum+1-len(data))])
			data = append(data, buffer[:n]...)
			if errors.Is(readErr, io.EOF) {
				break
			}
			if readErr != nil || len(data) > maximum {
				return 0, state("controller bundle read failed or exceeded its bound")
			}
		}
		return int64(len(data)), nil
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// within hands use one private bundle file and its size, then proves the file
// kept its identity and its name while use read the returned byte count.
func (a *controllerBundleArea) within(ctx context.Context, path string, maximum int64, use func(*os.File, int64) (int64, error)) error {
	if err := a.available(ctx, false); err != nil {
		return err
	}
	parts, err := bundleParts(path)
	if err != nil {
		return err
	}
	if maximum < 0 || maximum > maxBundleFileBytes {
		return state("controller bundle read exceeds its byte bound")
	}
	parent, name, close, err := a.parent(parts)
	if err != nil {
		return err
	}
	defer close()
	file, err := kernel.OpenRelative(parent, name, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return safeError(err)
	}
	defer file.Close()
	before, err := kernel.StatHandle(file)
	if err != nil || !privateBundleFile(before, parent) || before.Size < 0 || before.Size > maximum {
		return state("controller bundle file metadata is unsafe")
	}
	read, err := use(file, before.Size)
	if err != nil {
		return err
	}
	after, err := kernel.StatHandle(file)
	if err != nil || !kernel.SameFile(before, after) || after.Size != read {
		return state("controller bundle file changed during inspection")
	}
	current, err := kernel.OpenRelative(parent, name, kernel.PathHandle, 0)
	if err != nil {
		return state("controller bundle file was replaced")
	}
	actual, err := kernel.StatHandle(current)
	current.Close()
	if err != nil || !kernel.SameFile(after, actual) {
		return state("controller bundle file was replaced")
	}
	return a.available(ctx, false)
}

func (a *controllerBundleArea) EnsureDirectory(ctx context.Context, path string) error {
	if err := a.available(ctx, true); err != nil {
		return err
	}
	parts, err := bundleParts(path)
	if err != nil {
		return err
	}
	if !a.scanned {
		if err := a.Verify(ctx); err != nil {
			return err
		}
	}
	parent := a.dir
	owned := []*directory{}
	defer func() {
		for index := len(owned) - 1; index >= 0; index-- {
			owned[index].File.Close()
		}
	}()
	for _, name := range parts {
		child, err := kernel.OpenDirectory(parent, name)
		if errors.Is(err, syscall.ENOENT) {
			if a.entries >= maxBundleEntries {
				return state("controller bundle entry limit exceeded")
			}
			a.scanned = false
			child, err = a.store.newDirectory(ctx, parent, name)
			if err == nil {
				a.entries++
				a.scanned = true
			}
		}
		if err != nil {
			return err
		}
		owned = append(owned, child)
		parent = child
	}
	return a.available(ctx, true)
}

func (a *controllerBundleArea) Write(ctx context.Context, path string, data []byte, executable bool) error {
	if err := a.available(ctx, true); err != nil {
		return err
	}
	parts, err := bundleParts(path)
	if err != nil {
		return err
	}
	if len(data) > maxBundleFileBytes {
		return state("controller bundle file exceeds its byte bound")
	}
	if !a.scanned {
		if err := a.Verify(ctx); err != nil {
			return err
		}
	}
	if a.entries >= maxBundleEntries || int64(len(data)) > maxBundleBytes-a.bytes {
		return state("controller bundle capacity exceeded")
	}
	parent, name, close, err := a.parent(parts)
	if err != nil {
		return err
	}
	defer close()
	if err := a.store.checkpoint(ctx, checkpointBeforeControllerBundleWrite); err != nil {
		return err
	}
	if err := a.available(ctx, true); err != nil {
		return err
	}
	if err := parent.Verify(); err != nil {
		return err
	}
	mode := uint32(0600)
	if executable {
		mode = 0700
	}
	if err := a.writeFile(ctx, parent, name, data, mode); err != nil {
		return err
	}
	// The file's own contents are made durable before its rename, so its final
	// name only ever holds correct bytes. Its directory entry is not synced per
	// file: completion syncs the whole tree before sealing, and a rename lost to
	// a crash leaves the stage, which the area's next writer removes, or
	// nothing, so the exact replay publishes the file again.
	a.entries++
	a.bytes += int64(len(data))
	a.scanned = true
	return a.available(ctx, true)
}

// writeFile stages data under a reserved name beside name, syncs it, and
// renames it to name without replacing anything, so name only ever holds
// complete, synchronized bytes. Every failure before the rename, a
// cancellation included, removes the stage, and a failure proving the renamed
// file removes exactly that file. A stage a kill leaves is not bundle content:
// reads skip it and the area's next writer removes it.
func (a *controllerBundleArea) writeFile(ctx context.Context, parent *directory, name string, data []byte, mode uint32) error {
	stage, err := a.store.candidate(bundleStagePrefix)
	if err != nil {
		return err
	}
	file, err := kernel.OpenRelative(parent, stage, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL, mode)
	if err != nil {
		return safeError(err)
	}
	defer file.Close()
	a.scanned = false
	held := stage
	defer func() {
		if held == "" {
			return
		}
		if created, err := kernel.StatHandle(file); err == nil {
			discardCreated(parent, held, created)
		}
	}()
	before, err := kernel.StatHandle(file)
	if err != nil || !privateBundleFile(before, parent) || before.Mode&07777 != mode {
		return state("created controller bundle file is unsafe")
	}
	if err := a.store.checkpoint(ctx, checkpointAfterControllerBundleCreate); err != nil {
		return err
	}
	for remaining := data; len(remaining) > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := file.Write(remaining[:min(32768, len(remaining))])
		if err != nil || n == 0 {
			return storeFailure("controller bundle file could not be written", err)
		}
		remaining = remaining[n:]
	}
	if err := file.Sync(); err != nil {
		return storeFailure("controller bundle file durability is uncertain", err)
	}
	after, err := kernel.StatHandle(file)
	if err != nil || !kernel.SameIdentity(before, after) || after.Size != int64(len(data)) {
		return state("controller bundle file changed during publication")
	}
	if err := a.store.checkpoint(ctx, checkpointBeforeControllerBundleRename); err != nil {
		return err
	}
	if err := renameNoReplaceAt(parent, stage, name); err != nil {
		return safeError(err)
	}
	held = name
	// The rename moves the file's change time, so the proof compares the
	// handle's identity after it with what the parent now names.
	renamed, err := kernel.StatHandle(file)
	if err != nil || !kernel.SameIdentity(after, renamed) || renamed.Size != after.Size {
		return state("controller bundle file changed during publication")
	}
	current, err := kernel.OpenRelative(parent, name, kernel.PathHandle, 0)
	if err != nil {
		return state("controller bundle file was replaced")
	}
	actual, err := kernel.StatHandle(current)
	current.Close()
	if err != nil || !kernel.SameFile(renamed, actual) {
		return state("controller bundle file was replaced")
	}
	held = ""
	return nil
}

func (a *controllerBundleArea) Entries(ctx context.Context) ([]prerequisites.BundleEntry, error) {
	return a.list(ctx, a.writable())
}

// writable reports whether the area's write capability is open, which only a
// mutation holding the exclusive root lock grants, so no stage in it has a
// live writer.
func (a *controllerBundleArea) writable() bool {
	return a.writeAllowed && a.canWrite != nil && a.canWrite()
}

func (a *controllerBundleArea) isSealed() bool {
	if a.sealed != nil {
		return a.sealed()
	}
	return a.reservation.Mode == "sealed"
}

type bundleStage struct {
	name     string
	identity syscall.Stat_t
}

// list walks the bundle tree. A stage a killed write left is never listed: an
// unsealed area skips it, and with sweep removes it, while a sealed area,
// which completion swept before sealing, refuses one.
func (a *controllerBundleArea) list(ctx context.Context, sweep bool) ([]prerequisites.BundleEntry, error) {
	if err := a.available(ctx, false); err != nil {
		return nil, err
	}
	sealed := a.isSealed()
	entries, total := 0, int64(0)
	result := []prerequisites.BundleEntry{}
	var walk func(*directory, string, int) error
	walk = func(dir *directory, prefix string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > maxBundleDepth {
			return state("controller bundle tree exceeds its depth bound")
		}
		names, err := kernel.DirectoryNames(dir, maxBundleEntries-entries)
		if err != nil {
			return err
		}
		entries += len(names)
		if entries > maxBundleEntries {
			return state("controller bundle tree exceeds its entry bound")
		}
		var stages []bundleStage
		for _, name := range names {
			if bundleStageName(name) {
				identity, err := abandonedBundleStage(dir, name, sealed)
				if err != nil {
					return err
				}
				stages = append(stages, bundleStage{name: name, identity: identity})
				continue
			}
			if _, err := bundleParts(prefix + name); err != nil {
				return err
			}
			file, err := kernel.OpenRelative(dir, name, kernel.PathHandle, 0)
			if err != nil {
				return state("controller bundle entry is unsafe")
			}
			identity, err := kernel.StatHandle(file)
			file.Close()
			if err != nil {
				return err
			}
			if identity.Mode&syscall.S_IFMT == syscall.S_IFDIR {
				result = append(result, prerequisites.BundleEntry{Path: prefix + name, Directory: true})
				child, err := kernel.OpenDirectory(dir, name)
				if err != nil {
					return err
				}
				if !kernel.SameIdentity(identity, child.Identity) {
					child.File.Close()
					return state("controller bundle directory changed during inspection")
				}
				err = walk(child, prefix+name+"/", depth+1)
				child.File.Close()
				if err != nil {
					return err
				}
			} else {
				if !privateBundleFile(identity, dir) || identity.Size < 0 || identity.Size > maxBundleFileBytes || identity.Size > maxBundleBytes-total {
					return state("controller bundle file type, ownership, mode or size is unsafe")
				}
				total += identity.Size
				result = append(result, prerequisites.BundleEntry{Path: prefix + name, Executable: identity.Mode&07777 == 0700, Size: identity.Size})
			}
		}
		current, err := kernel.DirectoryNames(dir, maxBundleEntries)
		if err != nil || !slices.Equal(names, current) {
			return state("controller bundle entries changed during inspection")
		}
		entries -= len(stages)
		if sweep && len(stages) != 0 {
			if err := a.sweep(ctx, dir, stages); err != nil {
				return err
			}
		}
		return dir.Verify()
	}
	if err := walk(a.dir, "", 0); err != nil {
		return nil, err
	}
	if err := a.available(ctx, false); err != nil {
		return nil, err
	}
	a.entries, a.bytes, a.scanned = entries, total, true
	slices.SortFunc(result, func(a, b prerequisites.BundleEntry) int { return strings.Compare(a.Path, b.Path) })
	return result, nil
}

// abandonedBundleStage admits a listed stage only as a private regular file
// within the file bound on the area's device, and never in a sealed area.
func abandonedBundleStage(dir *directory, name string, sealed bool) (syscall.Stat_t, error) {
	if sealed {
		return syscall.Stat_t{}, state("sealed controller bundle holds an unpublished staging file")
	}
	file, err := kernel.OpenRelative(dir, name, kernel.PathHandle, 0)
	if err != nil {
		return syscall.Stat_t{}, state("controller bundle entry is unsafe")
	}
	identity, err := kernel.StatHandle(file)
	file.Close()
	if err != nil || !privateBundleFile(identity, dir) || identity.Size < 0 || identity.Size > maxBundleFileBytes {
		return syscall.Stat_t{}, state("controller bundle staging file is unsafe")
	}
	return identity, nil
}

// sweep removes the stages a killed write left in dir. Only a holder of the
// write capability or of completion's seal calls it, under the exclusive root
// lock, so no stage it removes has a live writer.
func (a *controllerBundleArea) sweep(ctx context.Context, dir *directory, stages []bundleStage) error {
	for _, stage := range stages {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := unlinkVerified(dir, stage.name, stage.identity, false); err != nil {
			return state("abandoned controller bundle staging file could not be removed")
		}
	}
	return a.store.syncDirectory(ctx, dir)
}

func (a *controllerBundleArea) Verify(ctx context.Context) error {
	_, err := a.Entries(ctx)
	return err
}

// Native assembly may write files outside Write. Completion establishes every
// bounded payload and directory's durability before the receipt seals the bundle.
func (a *controllerBundleArea) sync(ctx context.Context) error {
	entries, err := a.list(ctx, true)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Directory {
			continue
		}
		parts, err := bundleParts(entry.Path)
		if err != nil {
			return err
		}
		parent, name, close, err := a.parent(parts)
		if err != nil {
			return err
		}
		file, err := kernel.OpenRelative(parent, name, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			close()
			return err
		}
		before, err := kernel.StatHandle(file)
		if err == nil && (!privateBundleFile(before, parent) || before.Size != entry.Size || (before.Mode&07777 == 0700) != entry.Executable) {
			err = state("controller bundle file changed before durable sealing")
		}
		if err == nil {
			err = a.store.checkpoint(ctx, checkpointBeforeControllerBundleSync)
		}
		if err == nil {
			err = file.Sync()
		}
		after, statErr := kernel.StatHandle(file)
		file.Close()
		if err == nil && (statErr != nil || !kernel.SameFile(before, after)) {
			err = state("controller bundle file changed during durable sealing")
		}
		if err == nil {
			current, openErr := kernel.OpenRelative(parent, name, kernel.PathHandle, 0)
			if openErr != nil {
				err = openErr
			} else {
				actual, statErr := kernel.StatHandle(current)
				current.Close()
				if statErr != nil || !kernel.SameFile(after, actual) {
					err = state("controller bundle file was replaced during durable sealing")
				}
			}
		}
		close()
		if err != nil {
			return safeError(err)
		}
	}
	for index := len(entries) - 1; index >= 0; index-- {
		entry := entries[index]
		if !entry.Directory {
			continue
		}
		parts, err := bundleParts(entry.Path)
		if err != nil {
			return err
		}
		parent, name, close, err := a.parent(parts)
		if err != nil {
			return err
		}
		dir, err := kernel.OpenDirectory(parent, name)
		if err == nil {
			err = a.store.syncDirectory(ctx, dir)
			dir.File.Close()
		}
		close()
		if err != nil {
			return err
		}
	}
	if err := a.store.syncDirectory(ctx, a.dir); err != nil {
		return err
	}
	return a.Verify(ctx)
}

func (a *controllerBundleArea) Location(ctx context.Context) (prerequisites.BundleLocation, error) {
	if err := a.Verify(ctx); err != nil {
		return prerequisites.BundleLocation{}, err
	}
	a.scanned = false // A native child may change the tree before the next call.
	return prerequisites.BundleLocation{Path: a.dir.Path, Device: uint64(a.dir.Identity.Dev), Inode: a.dir.Identity.Ino, Writable: a.writable(), Sealed: a.isSealed()}, nil
}
