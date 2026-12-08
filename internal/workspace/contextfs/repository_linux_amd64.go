//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

var _ contexts.Repository = (*Store)(nil)

const (
	unsupportedRootStateMessage = "the context store root contains unsupported state"
	unsafeRootRemediation       = "nothing repairs it, because Bootwright never changes the owner or mode of an existing state root; " + otherBuildGuidance
	pendingRegistryMessage      = "context initialization is incomplete"
	pendingRegistryRemediation  = "retry init with the original options"
)

// unsafeRoot names what the state root is and what it must be.
func unsafeRoot(stat syscall.Stat_t, uid, gid uint32) error {
	return contexts.StateErrorWithRemediation(
		"the state root is "+kernel.FileKind(stat.Mode)+" owned by "+ownerText(stat.Uid, stat.Gid)+" with mode "+modeText(stat.Mode)+
			", but it must be a directory owned by "+ownerText(uid, gid)+" with mode 0700",
		unsafeRootRemediation)
}

func ownerText(uid, gid uint32) string {
	if uid == 0 && gid == 0 {
		return "root:root"
	}
	return strconv.FormatUint(uint64(uid), 10) + ":" + strconv.FormatUint(uint64(gid), 10)
}

func modeText(mode uint32) string {
	text := strconv.FormatUint(uint64(mode&07777), 8)
	for len(text) < 4 {
		text = "0" + text
	}
	return text
}

type missingRegistryError struct {
	failure     error
	recoverable bool
}

func (e *missingRegistryError) Error() string { return e.failure.Error() }

func (e *missingRegistryError) Unwrap() error { return e.failure }

func (s *Store) CheckInputDirectory(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := s.rootPath()
	if err != nil {
		return err
	}
	input, err := filepath.Abs(path)
	if err != nil || path == "" || !canonicalPath(input) || beneath(input, root) {
		return state("state root overlaps admitted input or input path is invalid")
	}
	return nil
}

func (s *Store) CheckInputFile(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !canonicalPath(path) || !validFrozenPath(filepath.Base(path), "yaml") {
		return diagnostics.NewFailureWithRemediation("input.read", "input file path cannot be recorded in a frozen revision", "",
			"pass a YAML file with a bounded UTF-8 path")
	}
	return s.CheckInputDirectory(ctx, filepath.Dir(path))
}

func safeError(err error) error {
	if err == nil {
		return nil
	}
	var failure *diagnostics.Failure
	if errors.As(err, &failure) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	const refused = "context storage could not be safely accessed"
	errno, found := storeErrno(err)
	switch {
	case !found:
		return state(refused)
	case capacityErrno(errno):
		return storeFailure(refused, errno)
	}
	return state(refused + ": " + errnoText(errno))
}

func (s *Store) View(ctx context.Context) (contexts.Registry, []contexts.Damage, error) {
	var registry contexts.Registry
	damage := []contexts.Damage{}
	scope := readScope{absent: errAbsentRoot, damaged: func(damaged map[string]contexts.Damage) { damage = damageList(damaged) }}
	err := s.withRead(ctx, syscall.LOCK_SH, scope, func(_ *directory, read contexts.Registry) error {
		registry = read
		return nil
	})
	if err == errAbsentRoot {
		return emptyRegistry(), []contexts.Damage{}, nil
	}
	if err != nil {
		return contexts.Registry{}, nil, err
	}
	return registry, damage, nil
}

var errAbsentRoot = errors.New("state root is absent")

// readScope is how one entry point's read prologue refuses an absent root or,
// when registered, an absent registry, and a root lock another command holds.
type readScope struct {
	absent     error
	registered bool
	unverified bool
	name       string
	every      bool
	damaged    func(map[string]contexts.Damage)
	immediate  bool
	held       func(error) error
}

func (s *Store) withRead(ctx context.Context, how int, scope readScope, callback func(*directory, contexts.Registry) error) error {
	root, err := s.openRoot(ctx, false, nil)
	if scope.absent != nil && errors.Is(err, syscall.ENOENT) {
		return scope.absent
	}
	if err != nil {
		return safeError(err)
	}
	defer root.File.Close()
	unlock := func() { syscall.Flock(int(root.File.Fd()), syscall.LOCK_UN) }
	switch {
	case how == syscall.LOCK_EX:
		var held func()
		if held, err = s.holdRoot(ctx, root); err == nil {
			unlock = held
		}
	case scope.immediate:
		err = kernel.LockShared(root)
	default:
		err = awaitRead(ctx, s, root)
	}
	if err != nil && scope.held != nil {
		return scope.held(err)
	}
	if err != nil {
		return err
	}
	defer unlock()
	registry, exists, err := readRegistry(ctx, root)
	if err != nil {
		return safeError(err)
	}
	if scope.registered && !exists {
		return scope.absent
	}
	if !scope.unverified {
		_, damaged, err := proveMappings(ctx, root, registry, "", nil, nil)
		if err != nil {
			return safeError(err)
		}
		if scope.every {
			if err := refuseEveryDamage(damaged); err != nil {
				return err
			}
		}
		if err := refuseDamage(damaged, scope.name); err != nil {
			return err
		}
		if scope.damaged != nil {
			scope.damaged(damaged)
		}
	}
	return callback(root, registry)
}

func readRegistry(ctx context.Context, root *directory) (contexts.Registry, bool, error) {
	registry, exists, err := decodeStoredRegistry(ctx, root)
	if err != nil || !exists {
		return registry, exists, err
	}
	if err := verifyRootEntries(ctx, root, registry); err != nil {
		return contexts.Registry{}, false, err
	}
	return registry, true, nil
}

func decodeStoredRegistry(ctx context.Context, root *directory) (contexts.Registry, bool, error) {
	data, err := readBounded(ctx, root, "registry.json", maxRegistry, false)
	if errors.Is(err, syscall.ENOENT) {
		held, listErr := rootHoldsEntries(root)
		if listErr != nil {
			return contexts.Registry{}, false, listErr
		}
		if !held {
			return emptyRegistry(), false, nil
		}
		_, _, recoverable, inspectErr := inspectInitialRegistry(ctx, root)
		if canceled := ctx.Err(); canceled != nil {
			return contexts.Registry{}, false, canceled
		}
		if inspectErr != nil {
			return contexts.Registry{}, false, &missingRegistryError{failure: missingRegistryState()}
		}
		if recoverable {
			return contexts.Registry{}, false, pendingInitialRegistry()
		}
		return contexts.Registry{}, false, &missingRegistryError{failure: anotherBuilds(missingRegistryState())}
	}
	if err != nil {
		return contexts.Registry{}, false, err
	}
	var registry contexts.Registry
	if err := decodeRecord(data, maxRegistry, &registry); err != nil {
		return contexts.Registry{}, false, err
	}
	if err := validateRegistry(registry); err != nil {
		return contexts.Registry{}, false, err
	}
	return registry, true, nil
}

func missingRegistryState() error {
	return contexts.StateErrorWithRemediation(missingRegistryMessage, storeRecoveryRemediation)
}

func unsupportedRootState() error {
	return contexts.StateErrorWithRemediation(
		unsupportedRootStateMessage,
		storeRecoveryRemediation,
	)
}

func unattributedRootEntry() error {
	return &unattributedEntryState{failure: unsupportedRootState()}
}

func pendingInitialRegistry() error {
	return &missingRegistryError{
		failure:     contexts.StateErrorWithRemediation(pendingRegistryMessage, pendingRegistryRemediation),
		recoverable: true,
	}
}

func initialRegistryRecoveryError(message string) error {
	return contexts.StateErrorWithRemediation(message, pendingRegistryRemediation)
}

func uncertainInitialRegistryRecovery() error {
	return contexts.StateErrorWithRemediation(
		"context initialization may have completed",
		pendingRegistryRemediation,
	)
}

func uncertainRegistryPublication() error {
	return contexts.StateErrorWithRemediation(
		"registry publication may have completed, but its disk state is unconfirmed",
		"inspect the target context, then retry the same command",
	)
}

func pendingInitialRegistryName(name string) bool {
	const suffix = ".json"
	return strings.HasSuffix(name, suffix) && identifier(strings.TrimSuffix(name, suffix), "pending-")
}

func rootEntryNames(root *directory, maximum int) ([]string, error) {
	names, err := kernel.HeldNames(root, maximum)
	if err != nil {
		return nil, rootListingError(err)
	}
	return names, nil
}

// rootHoldsEntries answers whether the state root holds any entry, listing it
// through a fresh handle so the held one keeps its directory offset.
func rootHoldsEntries(root *directory) (bool, error) {
	_, err := kernel.HeldNames(root, 0)
	var failed *kernel.ListingFailure
	if errors.As(err, &failed) && failed.Kind == kernel.ListingOverLimit {
		return true, nil
	}
	return false, rootListingError(err)
}

func rootListingError(err error) error {
	var failed *kernel.ListingFailure
	if !errors.As(err, &failed) {
		return err
	}
	switch failed.Kind {
	case kernel.ListingReplaced:
		return state("state root changed during enumeration")
	case kernel.ListingOverLimit:
		return state("state root entry count exceeds its limit")
	}
	return state("state root cannot be enumerated safely")
}

func soleRootEntry(root *directory) (string, bool, error) {
	names, err := rootEntryNames(root, 2)
	if err != nil || len(names) != 1 {
		return "", false, err
	}
	return names[0], true, nil
}

func inspectInitialRegistry(ctx context.Context, root *directory) (string, syscall.Stat_t, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", syscall.Stat_t{}, false, err
	}
	name, sole, err := soleRootEntry(root)
	if err != nil || !sole || !pendingInitialRegistryName(name) {
		return "", syscall.Stat_t{}, false, err
	}
	want, err := encodeRecord(emptyRegistry(), maxRegistry)
	if err != nil {
		return "", syscall.Stat_t{}, false, err
	}
	data, identity, err := readBoundedIdentity(ctx, root, name, maxRegistry, true)
	if err != nil || !bytes.Equal(data, want) {
		return "", syscall.Stat_t{}, false, err
	}
	return name, identity, true, nil
}

// verifyRootEntries admits only the store's own published objects: the
// registry, the context container, the media container, the controller container
// holding setup and a declared controller subtree, and bounded private files
// left by an interrupted registry replacement. Anything else is
// unattributable state that only a complete restore can resolve.
func verifyRootEntries(ctx context.Context, root *directory, registry contexts.Registry) error {
	names, err := rootEntryNames(root, maxContexts+1)
	if err != nil {
		return unsupportedRootState()
	}
	var unattributed error
	for _, name := range names {
		switch name {
		case "registry.json":
		case "contexts":
			dir, err := kernel.OpenDirectory(root, name)
			if err != nil {
				return err
			}
			dir.File.Close()
		case controllerContainer:
			if err := verifyControllerContainer(root, registry); isUnattributedEntry(err) {
				unattributed = err
			} else if err != nil {
				return err
			}
		case mediaContainer, artifactContainer:
			dir, err := kernel.OpenDirectory(root, name)
			if err != nil {
				return err
			}
			dir.File.Close()
		default:
			if !pendingInitialRegistryName(name) {
				unattributed = unattributedRootEntry()
				continue
			}
			if err := verifyIgnoredRegistryStage(ctx, root, name); err != nil {
				if canceled := ctx.Err(); canceled != nil {
					return canceled
				}
				return unsupportedRootState()
			}
		}
	}
	current, err := rootEntryNames(root, maxContexts+1)
	if err != nil || !slices.Equal(names, current) {
		return unsupportedRootState()
	}
	if err := root.Verify(); err != nil {
		return err
	}
	return unattributed
}

func verifyControllerContainer(root *directory, registry contexts.Registry) error {
	host, err := kernel.OpenDirectory(root, controllerContainer)
	if err != nil {
		return err
	}
	defer host.File.Close()
	names, err := kernel.DirectoryNames(host, maxContexts+1)
	if err != nil {
		return unsupportedRootState()
	}
	var unattributed error
	for _, name := range names {
		switch name {
		case installSubtree:
			dir, err := kernel.OpenDirectory(host, name)
			if err != nil {
				return err
			}
			dir.File.Close()
		case controllerSubtree:
			if err := verifyControllerEntry(host, registry); err != nil {
				return err
			}
		default:
			unattributed = unattributedRootEntry()
		}
	}
	if err := host.Verify(); err != nil {
		return err
	}
	return unattributed
}

func verifyControllerEntry(host *directory, registry contexts.Registry) error {
	if registry.Controller == (contexts.ControllerDescriptor{}) {
		return state("context store contains an undeclared controller subtree")
	}
	dir, err := kernel.OpenDirectory(host, controllerSubtree)
	if err != nil {
		return err
	}
	replaced := registry.Controller.DirectoryInode != 0 && !recordedDirectory(dir, registry.Controller.DirectoryInode, registry.Controller.DirectoryBirth)
	dir.File.Close()
	if replaced {
		return state("controller directory was replaced")
	}
	return nil
}

func verifyIgnoredRegistryStage(ctx context.Context, root *directory, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := kernel.OpenRelative(root, name, kernel.PathHandle, 0)
	if err != nil {
		return err
	}
	before, err := kernel.StatHandle(file)
	file.Close()
	if err != nil || before.Dev != root.Identity.Dev || !kernel.Private(before, syscall.S_IFREG, root.Identity.Uid, root.Identity.Gid) || before.Size < 0 || before.Size > maxRegistry {
		return state("unpublished registry stage is unsafe")
	}
	file, err = kernel.OpenRelative(root, name, kernel.PathHandle, 0)
	if err != nil {
		return err
	}
	after, err := kernel.StatHandle(file)
	file.Close()
	if err != nil || !kernel.SameFile(before, after) {
		return state("unpublished registry stage changed during verification")
	}
	return root.Verify()
}

func (s *Store) syncPendingInitialRegistry(ctx context.Context, root *directory, name string, expected syscall.Stat_t) (syscall.Stat_t, error) {
	file, err := kernel.OpenRelative(root, name, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return syscall.Stat_t{}, initialRegistryRecoveryError("pending initial registry cannot be verified")
	}
	defer file.Close()
	before, err := kernel.StatHandle(file)
	if err != nil || !kernel.SameFile(expected, before) {
		return syscall.Stat_t{}, initialRegistryRecoveryError("pending initial registry changed during recovery")
	}
	if err := s.checkpoint(ctx, checkpointSyncInitialRegistryFile); err != nil {
		return syscall.Stat_t{}, err
	}
	if err := file.Sync(); err != nil {
		return syscall.Stat_t{}, initialRegistryRecoveryError("pending initial registry durability could not be established")
	}
	after, err := kernel.StatHandle(file)
	if err != nil || !kernel.SameFile(before, after) {
		return syscall.Stat_t{}, initialRegistryRecoveryError("pending initial registry changed during recovery")
	}
	if err := root.Verify(); err != nil {
		return syscall.Stat_t{}, initialRegistryRecoveryError("state root changed during initial registry recovery")
	}
	return after, nil
}

func (s *Store) recoverInitialRegistry(ctx context.Context, root *directory) (bool, error) {
	name, identity, recoverable, err := inspectInitialRegistry(ctx, root)
	if err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return false, canceled
		}
		return false, initialRegistryRecoveryError("pending initial registry cannot be inspected safely")
	}
	if !recoverable {
		return false, initialRegistryRecoveryError("pending initial registry changed before recovery")
	}
	identity, err = s.syncPendingInitialRegistry(ctx, root, name, identity)
	if err != nil {
		return false, err
	}
	if err := s.checkpoint(ctx, checkpointBeforeInitialRegistryRecovery); err != nil {
		return false, err
	}
	currentName, currentIdentity, recoverable, err := inspectInitialRegistry(ctx, root)
	if err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return false, canceled
		}
		return false, initialRegistryRecoveryError("pending initial registry cannot be reverified safely")
	}
	if !recoverable || currentName != name || !kernel.SameFile(identity, currentIdentity) {
		return false, initialRegistryRecoveryError("pending initial registry changed during recovery")
	}
	if err := renameNoReplaceAt(root, name, "registry.json"); err != nil {
		return false, initialRegistryRecoveryError("initial registry could not be atomically recovered")
	}
	want, err := encodeRecord(emptyRegistry(), maxRegistry)
	if err != nil {
		return false, uncertainInitialRegistryRecovery()
	}
	published, publishedIdentity, err := readBoundedIdentity(ctx, root, "registry.json", maxRegistry, true)
	if err != nil || !bytes.Equal(published, want) || !kernel.SameIdentity(currentIdentity, publishedIdentity) {
		return false, uncertainInitialRegistryRecovery()
	}
	if err := s.checkpoint(ctx, checkpointAfterInitialRegistryRecovery); err != nil {
		return false, uncertainInitialRegistryRecovery()
	}
	entry, sole, err := soleRootEntry(root)
	if err != nil || !sole || entry != "registry.json" {
		return false, uncertainInitialRegistryRecovery()
	}
	if err := s.syncDirectory(ctx, root); err != nil {
		return false, uncertainInitialRegistryRecovery()
	}
	entry, sole, err = soleRootEntry(root)
	if err != nil || !sole || entry != "registry.json" {
		return false, uncertainInitialRegistryRecovery()
	}
	final, finalIdentity, err := readBoundedIdentity(ctx, root, "registry.json", maxRegistry, true)
	if err != nil || !bytes.Equal(final, want) || !kernel.SameFile(publishedIdentity, finalIdentity) {
		return false, uncertainInitialRegistryRecovery()
	}
	return true, nil
}

type provenMappings map[contexts.Record]int64

// proveMappings proves every ready context's mapping except skip's; store
// damage refuses, and a context's own damage is returned under its name.
func proveMappings(ctx context.Context, root *directory, registry contexts.Registry, skip string, proven provenMappings, leased map[string]*directory) (provenMappings, map[string]contexts.Damage, error) {
	if _, err := readControllerStored(ctx, root, registry); err != nil {
		return nil, nil, err
	}
	sizes := provenMappings{}
	damaged := map[string]contexts.Damage{}
	fresh := make([]bool, len(registry.Contexts))
	for index, record := range registry.Contexts {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if record.Mode != contexts.Ready || record.Name == skip {
			continue
		}
		size, known := proven[record]
		if _, held := leased[record.Name]; !known || held {
			var err error
			if size, err = verifyContextMapping(ctx, root, record); err != nil {
				damage, scoped := damageOf(err)
				if !scoped {
					return nil, nil, err
				}
				damaged[record.Name] = damage
				continue
			}
			fresh[index] = true
		}
		sizes[record] = size
	}
	if err := manifestBound(sizes, damaged); err != nil {
		return nil, nil, err
	}
	for index, record := range registry.Contexts {
		if !fresh[index] || record.Revision == "" {
			continue
		}
		_, _, close, err := openManifestBounded(ctx, root, record, int(sizes[record]))
		if err != nil {
			entry := "contexts/" + record.Name + "/desired-state/revisions/" + record.Revision + "/manifest.json"
			damage, scoped := damageOf(contextDamage(ctx, record.Name, entry, err, purgeRemediation(record.Name)))
			if !scoped {
				return nil, nil, ctx.Err()
			}
			delete(sizes, record)
			damaged[record.Name] = damage
			continue
		}
		close()
	}
	if err := manifestBound(sizes, damaged); err != nil {
		return nil, nil, err
	}
	return sizes, damaged, root.Verify()
}

// manifestBound counts each damaged context at the per-manifest bound.
func manifestBound(sizes provenMappings, damaged map[string]contexts.Damage) error {
	total := int64(0)
	for _, size := range sizes {
		total += size
	}
	total += int64(len(damaged)) * maxManifest
	if total <= maxAllManifests {
		return nil
	}
	if len(damaged) == 0 {
		return state("aggregate referenced manifest bytes exceed their limit")
	}
	names, exits := slices.Sorted(maps.Keys(damaged)), []string{}
	for _, name := range names {
		exits = append(exits, name+": "+damaged[name].Exit)
	}
	bound := strconv.Itoa(maxManifest>>20) + " MiB bound"
	counted := "context " + names[0] + " cannot be verified and counts at its " + bound
	if len(names) > 1 {
		counted = "contexts " + strings.Join(names, ", ") + " cannot be verified and count at their " + bound
	}
	return contexts.Damage{
		Scope:   contexts.StoreDamage,
		Code:    "context.state",
		Message: "aggregate referenced manifest bytes exceed their limit: " + counted,
		Exit:    "follow the remedy for each affected context: " + strings.Join(exits, "; "),
	}.Refusal()
}

type damagedContext struct {
	damage  contexts.Damage
	failure error
}

func (e *damagedContext) Error() string { return e.failure.Error() }

func (e *damagedContext) Unwrap() error { return e.failure }

func damageOf(err error) (contexts.Damage, bool) {
	var damaged *damagedContext
	if !errors.As(err, &damaged) {
		return contexts.Damage{}, false
	}
	return damaged.damage, true
}

func refuseDamage(damaged map[string]contexts.Damage, name string) error {
	if damage, found := damaged[name]; found && name != "" {
		return damage.Refusal()
	}
	return nil
}

func refuseEveryDamage(damaged map[string]contexts.Damage) error {
	if len(damaged) == 0 {
		return nil
	}
	failure := &diagnostics.Failure{}
	for _, name := range slices.Sorted(maps.Keys(damaged)) {
		failure.Diagnostics = append(failure.Diagnostics, diagnostics.Of(damaged[name].Refusal())...)
	}
	return failure
}

func damageList(damaged map[string]contexts.Damage) []contexts.Damage {
	list := []contexts.Damage{}
	for _, name := range slices.Sorted(maps.Keys(damaged)) {
		list = append(list, damaged[name])
	}
	return list
}

// restoreStoreRemediation names damage a context's deletion cannot run over:
// no supported command recovers it, because the store has no restore.
const restoreStoreRemediation = "no supported command recovers it, because Bootwright supports no restore of its store: keep the state root as it is and report the refusal"

func detachRemediation(name string) string {
	return "detach the context and leave its directory in place with bootwright context delete --name " + name + " --purge --allow-orphans"
}

func purgeRemediation(name string) string {
	return "delete it with bootwright context delete --name " + name + " --purge"
}

// entryRemediation is the exit of a configuration or revision entry the store
// could not open: the purge removes a missing one, but one it refuses to open,
// for its type, owner, permissions, link count or a kernel error, refuses the
// purge too.
func entryRemediation(name string, err error) string {
	if errors.Is(err, syscall.ENOENT) {
		return purgeRemediation(name)
	}
	return detachRemediation(name)
}

func abandonRemediation(name string) string {
	return "abandon it with bootwright context delete --name " + name + " --purge --allow-orphans: its directory is gone, so what it owned cannot be listed"
}

// contextDamage names a ready context whose mapping failed verification: the
// context, the entry relative to the state root and the kernel's answer or the
// store's own refusal, never the root's absolute path, with that damage's exit.
func contextDamage(ctx context.Context, name, entry string, cause error, remediation string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	message := "context " + name + " cannot be verified: " + entry
	if text := storeCauseText(cause); text != "" {
		message += ": " + text
	}
	damage := contexts.Damage{Scope: contexts.ContextDamage, Subject: name, Entry: entry, Code: "context.state", Message: message, Exit: remediation}
	return &damagedContext{damage: damage, failure: damage.Refusal()}
}

// reservationDamage names a context whose reservation failed verification;
// any other error passes unchanged.
func reservationDamage(ctx context.Context, name string, err error) error {
	var damaged *reservationFailure
	if !errors.As(err, &damaged) {
		return err
	}
	remedy := detachRemediation(name)
	if errors.Is(damaged.cause, syscall.ENOENT) {
		remedy = "purge the verified directory with bootwright context delete --name " + name + " --purge --allow-orphans"
	}
	return contextDamage(ctx, name, "contexts/"+name+"/"+damaged.entry, damaged.cause, remedy)
}

// verifyContextMapping proves one ready context's directory, reservation,
// configuration and selected revision, and returns the size of the manifest
// that revision references.
func verifyContextMapping(ctx context.Context, root *directory, record contexts.Record) (int64, error) {
	container, err := kernel.OpenDirectory(root, "contexts")
	if err != nil {
		if damage, scoped := damageOf(contextDamage(ctx, record.Name, "contexts", err, restoreStoreRemediation)); scoped {
			return 0, damage.Refusal()
		}
		return 0, ctx.Err()
	}
	defer container.File.Close()
	entry := "contexts/" + record.Name
	dir, err := kernel.OpenDirectory(container, record.Name)
	switch {
	case errors.Is(err, syscall.ENOENT):
		return 0, contextDamage(ctx, record.Name, entry, err, abandonRemediation(record.Name))
	case err != nil:
		return 0, contextDamage(ctx, record.Name, entry, err, detachRemediation(record.Name))
	}
	defer dir.File.Close()
	if record.DirectoryInode != 0 && !recordedDirectory(dir, record.DirectoryInode, record.DirectoryBirth) {
		return 0, contextDamage(ctx, record.Name, entry, state("context directory was replaced"), detachRemediation(record.Name))
	}
	if err := verifyReservation(ctx, dir, record); err != nil {
		return 0, reservationDamage(ctx, record.Name, err)
	}
	config, err := readBounded(ctx, dir, "context.yaml", maxRecord, true)
	if err != nil {
		return 0, contextDamage(ctx, record.Name, entry+"/context.yaml", err, entryRemediation(record.Name, err))
	}
	parsed, err := contexts.ParseConfiguration(record.Name, config)
	if err != nil || !bytes.Equal(config, parsed.Canonical()) || parsed.SecretStore.Type != record.SecretStoreType {
		return 0, contextDamage(ctx, record.Name, entry+"/context.yaml", state("persisted context configuration is inconsistent"), purgeRemediation(record.Name))
	}
	if record.Revision == "" {
		return 0, nil
	}
	return verifyRevisionMapping(ctx, dir, record)
}

func verifyRevisionMapping(ctx context.Context, dir *directory, record contexts.Record) (int64, error) {
	entry := "contexts/" + record.Name
	owned := []*directory{}
	defer func() {
		for i := len(owned) - 1; i >= 0; i-- {
			owned[i].File.Close()
		}
	}()
	parent := dir
	for _, name := range []string{"desired-state", "revisions", record.Revision} {
		entry += "/" + name
		child, err := kernel.OpenDirectory(parent, name)
		if err != nil {
			return 0, contextDamage(ctx, record.Name, entry, err, entryRemediation(record.Name, err))
		}
		owned = append(owned, child)
		parent = child
	}
	entry += "/manifest.json"
	file, err := kernel.OpenRelative(parent, "manifest.json", kernel.PathHandle, 0)
	if err != nil {
		return 0, contextDamage(ctx, record.Name, entry, err, entryRemediation(record.Name, err))
	}
	stat, err := kernel.StatHandle(file)
	file.Close()
	if err != nil || !kernel.Private(stat, syscall.S_IFREG, parent.Identity.Uid, parent.Identity.Gid) {
		return 0, contextDamage(ctx, record.Name, entry, state("manifest handle is unsafe"), detachRemediation(record.Name))
	}
	if stat.Size < 0 || stat.Size > maxManifest {
		return 0, contextDamage(ctx, record.Name, entry, state("manifest exceeds its byte limit"), purgeRemediation(record.Name))
	}
	return stat.Size, nil
}

func openContext(root *directory, record contexts.Record) (*directory, *directory, error) {
	container, err := kernel.OpenDirectory(root, "contexts")
	if err != nil {
		return nil, nil, err
	}
	dir, err := kernel.OpenDirectory(container, record.Name)
	if err != nil {
		container.File.Close()
		return nil, nil, err
	}
	if record.DirectoryInode != 0 && !recordedDirectory(dir, record.DirectoryInode, record.DirectoryBirth) {
		dir.File.Close()
		container.File.Close()
		return nil, nil, state("context directory was replaced")
	}
	return container, dir, nil
}

// reservationFailure is a context reservation that failed verification. Its
// diagnostic is the one every caller reports; a refusal naming the context
// reads the entry, relative to the context directory, and the cause.
type reservationFailure struct {
	failure error
	entry   string
	cause   error
}

func (e *reservationFailure) Error() string { return e.failure.Error() }

func (e *reservationFailure) Unwrap() error { return e.failure }

func verifyReservation(ctx context.Context, dir *directory, expected contexts.Record) error {
	runtime, err := kernel.OpenDirectory(dir, "state")
	if err != nil {
		return &reservationFailure{state("context reservation directory is missing or unsafe"), "state", err}
	}
	defer runtime.File.Close()
	data, err := readBounded(ctx, runtime, "reservation.json", maxRecord, true)
	if err != nil {
		return &reservationFailure{state("context reservation is missing or unsafe"), "state/reservation.json", err}
	}
	var record reservation
	if err := decodeRecord(data, maxRecord, &record); err != nil {
		return &reservationFailure{err, "state/reservation.json", err}
	}
	if err := validateReservation(record, expected); err != nil {
		return &reservationFailure{err, "state/reservation.json", err}
	}
	return nil
}

func readMutation(ctx context.Context, dir *directory) ([]byte, error) {
	return readEvidence(ctx, dir, false)
}

// readReadyMutation reads a ready context's mutation evidence. Evidence absent
// from its present directory reads as empty, which no guard reads, so the
// context refuses and is abandoned as one with corrupt evidence is, not as
// storage that cannot be accessed. Initialization and publication still
// require the file.
func readReadyMutation(ctx context.Context, dir *directory) ([]byte, error) {
	return readEvidence(ctx, dir, true)
}

func readEvidence(ctx context.Context, dir *directory, absentReadsEmpty bool) ([]byte, error) {
	runtime, err := kernel.OpenDirectory(dir, "state")
	if err != nil {
		return nil, err
	}
	defer runtime.File.Close()
	data, err := readBounded(ctx, runtime, "mutation.json", maxRecord, true)
	if absentReadsEmpty && errors.Is(err, syscall.ENOENT) {
		return []byte{}, nil
	}
	if err != nil && !errors.Is(err, syscall.ENOENT) && ctx.Err() == nil {
		return nil, contextDamage(ctx, dir.Name, storeEntry(runtime, "mutation.json"), err, detachRemediation(dir.Name))
	}
	return data, err
}

func (s *Store) ReadInputs(ctx context.Context, name string) (desiredstate.Sources, error) {
	if !contextName(name) {
		return desiredstate.Sources{}, state("no valid current context is selected")
	}
	var result desiredstate.Sources
	err := s.withRead(ctx, syscall.LOCK_SH, readScope{absent: contexts.AbsentContext(name), name: name}, func(root *directory, registry contexts.Registry) error {
		record, err := namedRecord(registry, name)
		if err != nil {
			return err
		}
		if record.Mode != contexts.Ready {
			return contexts.NotReady(record)
		}
		if record.Revision == "" {
			return contexts.MissingInput(record.Name)
		}
		read, err := readSnapshot(ctx, root, record)
		result = read
		return safeError(err)
	})
	if err != nil {
		return desiredstate.Sources{}, err
	}
	return result, nil
}

// emptyStore is the refusal of a transaction over a store that holds no
// context yet, which a caller asked for one name tells from every other
// refusal by contexts.ErrNoContexts.
func emptyStore() error { return &noContexts{contexts.NoContexts()} }

type noContexts struct{ failure error }

func (e *noContexts) Error() string { return e.failure.Error() }

func (e *noContexts) Unwrap() error { return e.failure }

func (e *noContexts) Is(target error) bool { return target == contexts.ErrNoContexts }

func (s *Store) Transact(ctx context.Context, create bool, inputs []string, callback func(contexts.Transaction) error) error {
	if callback == nil {
		return s.transact(ctx, create, inputs, "", nil)
	}
	return s.transact(ctx, create, inputs, "", func(tx *transaction) error { return callback(tx) })
}

// Inspect serves the reads of Transact, or of TransactDeletion when scope
// names a context, under the shared root lock and shared context leases. It
// collects, repairs and publishes nothing, and every write of its
// transaction refuses, so a command presents its plan from it and prompts
// with no lock held.
func (s *Store) Inspect(ctx context.Context, scope string, callback func(contexts.Transaction) error) error {
	if scope != "" && !contextName(scope) {
		if err := ctx.Err(); err != nil {
			return err
		}
		return state("context name is invalid")
	}
	if callback == nil {
		return state("context inspection callback is missing")
	}
	return s.transactHeld(ctx, false, inspectTransaction, nil, scope, func(tx *transaction) error {
		if scope != "" {
			return callback(&deletionTransaction{tx: tx, name: scope})
		}
		return callback(tx)
	})
}

// TransactDeletion is the registry transaction of one context's deletion. It
// takes the exclusive root lock and verifies and collects exactly as Transact
// does, except that it leaves the named context's own mapping to that
// deletion, which may find it damaged. Its transaction serves only the
// deletion of that context.
func (s *Store) TransactDeletion(ctx context.Context, name string, callback func(contexts.Transaction) error) error {
	if !contextName(name) {
		if err := ctx.Err(); err != nil {
			return err
		}
		return state("context name is invalid")
	}
	if callback == nil {
		return s.transact(ctx, false, nil, name, nil)
	}
	return s.transact(ctx, false, nil, name, func(tx *transaction) error {
		return callback(&deletionTransaction{tx: tx, name: name})
	})
}

// transact waits out a shorter root holder, then holds the exclusive root lock
// across one registry transaction. scope names a deletion's unverified context.
func (s *Store) transact(ctx context.Context, create bool, inputs []string, scope string, callback func(*transaction) error) error {
	return s.transactHeld(ctx, create, collectBeforeMutation, inputs, scope, callback)
}

type transactionMode uint8

const (
	collectBeforeMutation transactionMode = iota
	inspectTransaction
	collectAfterAdmission
)

// transactHeld holds the root lock across one registry transaction: the
// exclusive one, or the shared one of a transaction that only reads, which
// collects nothing.
func (s *Store) transactHeld(ctx context.Context, create bool, mode transactionMode, inputs []string, scope string, callback func(*transaction) error) error {
	root, err := s.openRoot(ctx, create, inputs)
	if !create && errors.Is(err, syscall.ENOENT) {
		return emptyStore()
	}
	if err != nil {
		return safeError(err)
	}
	defer root.File.Close()
	var unlock func()
	if mode == inspectTransaction {
		err = awaitRead(ctx, s, root)
		unlock = sync.OnceFunc(func() { syscall.Flock(int(root.File.Fd()), syscall.LOCK_UN) })
	} else {
		unlock, err = s.holdRoot(ctx, root)
	}
	if err != nil {
		return safeError(err)
	}
	defer unlock()
	registry, exists, err := readRegistry(ctx, root)
	var missing *missingRegistryError
	if create && errors.As(err, &missing) && missing.recoverable {
		recovered, recoveryErr := s.recoverInitialRegistry(ctx, root)
		if recoveryErr != nil {
			return safeError(recoveryErr)
		}
		if recovered {
			registry, exists, err = readRegistry(ctx, root)
		}
	}
	if err != nil {
		return safeError(err)
	}
	if !exists {
		if !create {
			return emptyStore()
		}
		if err := s.publishInitialRegistry(ctx, root, registry); err != nil {
			return safeError(err)
		}
	}
	mappings, damaged, err := proveMappings(ctx, root, registry, scope, nil, nil)
	if err != nil {
		return safeError(err)
	}
	if mode == collectBeforeMutation {
		if err := s.collectControllerStages(ctx, root, registry); err != nil {
			return safeError(err)
		}
		if err := s.collectRegistryStages(ctx, root); err != nil {
			return safeError(err)
		}
	}
	expected, err := registryExpectation(ctx, root, registry)
	if err != nil {
		return safeError(err)
	}
	tx := &transaction{store: s, root: root, unlockRoot: unlock, registry: registry, mappings: mappings, damaged: damaged, leases: make(map[string]*directory), holders: make(map[string]func()), evidence: make(map[string][]byte), shared: mode == inspectTransaction, deferCollection: mode == collectAfterAdmission}
	tx.expected = expected
	tx.deletionScope = scope
	defer tx.close()
	if callback == nil {
		return state("context transaction callback is missing")
	}
	if err := callback(tx); err != nil {
		return safeError(err)
	}
	return nil
}

type transaction struct {
	deferCollection     bool
	store               *Store
	root                *directory
	unlockRoot          func()
	holders             map[string]func()
	container           *directory
	registry            contexts.Registry
	mappings            provenMappings
	damaged             map[string]contexts.Damage
	leases              map[string]*directory
	evidence            map[string][]byte
	indexes             map[string][]byte
	lost                map[string]bool
	deletionScope       string
	missingReservation  error
	detachContext       bool
	committed           bool
	closed              bool
	expected            *expectedRegistry
	controllerInputs    map[string]string
	controllerEvidence  *controllerStored
	candidateSelections map[string]candidateSelection
	// shared marks a transaction under the shared root lock, which only
	// reads: its leases are shared and every write refuses.
	shared bool
}

func (t *transaction) close() {
	t.closed = true
	for name, dir := range t.leases {
		if release := t.holders[name]; release != nil {
			release()
		}
		syscall.Flock(int(dir.File.Fd()), syscall.LOCK_UN)
		dir.File.Close()
	}
	if t.container != nil {
		t.container.File.Close()
	}
}

func (t *transaction) available(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if t.closed || t.committed {
		return state("context transaction has already finished")
	}
	return t.root.Verify()
}

func (t *transaction) Registry() contexts.Registry { return cloneRegistry(t.registry) }

// writable is available for a write, which a shared transaction refuses.
func (t *transaction) writable(ctx context.Context) error {
	if err := t.available(ctx); err != nil {
		return err
	}
	if t.shared {
		return state("a context inspection writes nothing")
	}
	return nil
}

func (t *transaction) record(name string) (contexts.Record, error) {
	for _, record := range t.registry.Contexts {
		if record.Name == name {
			return record, nil
		}
	}
	return contexts.Record{}, state("context name has no registry reservation")
}

func (t *transaction) undamaged(name string) error {
	return refuseDamage(t.damaged, name)
}

func (t *transaction) contextDirectory(ctx context.Context, name string) (*directory, error) {
	if !contextName(name) {
		return nil, state("context name is invalid")
	}
	if err := t.undamaged(name); err != nil {
		return nil, err
	}
	record, err := t.record(name)
	if err != nil {
		return nil, err
	}
	if t.container == nil {
		t.container, err = kernel.OpenDirectory(t.root, "contexts")
		if err != nil {
			return nil, err
		}
	}
	dir, err := kernel.OpenDirectory(t.container, record.Name)
	if err != nil {
		if !errors.Is(err, syscall.ENOENT) {
			err = t.unprovedDeletion(ctx, record, err)
		}
		return nil, err
	}
	if record.DirectoryInode != 0 && !recordedDirectory(dir, record.DirectoryInode, record.DirectoryBirth) {
		dir.File.Close()
		return nil, t.unprovedDeletion(ctx, record, state("context directory was replaced"))
	}
	return dir, nil
}

func (t *transaction) save(ctx context.Context, registry contexts.Registry) error {
	slices.SortFunc(registry.Contexts, func(a, b contexts.Record) int {
		if a.Name < b.Name {
			return -1
		}
		if a.Name > b.Name {
			return 1
		}
		return 0
	})
	if err := validateRegistry(registry); err != nil {
		return err
	}
	if err := t.store.replaceRegistry(ctx, t.root, registry, t.expected, func(ctx context.Context) error {
		return t.proveSelectionReceipts(ctx, registry)
	}); err != nil {
		return err
	}
	t.registry = cloneRegistry(registry)
	expected, err := registryExpectation(ctx, t.root, t.registry)
	if err != nil {
		return err
	}
	t.expected = expected
	return nil
}

// An interrupted rename can be visible without being durable. Explicit retries
// establish the recorded intent before they create or remove context content.
func (t *transaction) syncIntent(ctx context.Context) error {
	for pass := range 2 {
		actual, err := registryExpectation(ctx, t.root, t.registry)
		if err != nil {
			return err
		}
		if t.expected == nil || !kernel.SameFile(actual.identity, t.expected.identity) || !bytes.Equal(actual.data, t.expected.data) {
			return state("context intent changed before retry")
		}
		if pass == 0 {
			if err := t.store.syncDirectory(ctx, t.root); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *transaction) MutationState(ctx context.Context, name string) ([]byte, error) {
	if err := t.available(ctx); err != nil {
		return nil, err
	}
	if err := t.undamaged(name); err != nil {
		return nil, err
	}
	if err := t.checkControllerRecovery(ctx, name); err != nil {
		return nil, err
	}
	if prior, ok := t.evidence[name]; ok {
		if dir := t.leases[name]; dir != nil {
			if err := t.readIndex(ctx, dir, name); err != nil {
				return nil, err
			}
		}
		return slices.Clone(prior), nil
	}
	dir, err := t.leaseContext(ctx, name)
	if err != nil {
		return nil, err
	}
	if t.deletionScope == name {
		record, err := t.record(name)
		if err != nil {
			return nil, err
		}
		remaining := maxContextEntries
		if err := t.store.walkContextTree(ctx, dir, "", previewContextTree, &remaining); err != nil {
			return nil, t.unprovedDeletion(ctx, record, err)
		}
		if t.missingReservation != nil {
			if err := t.readIndex(ctx, dir, name); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
			} else if _, err := t.CurrentOperation(ctx, name); errors.Is(err, contexts.ErrForeignOperationEvidence) {
				return nil, t.unprovedDeletion(ctx, record, err)
			}
			return nil, t.missingReservation
		}
	}
	read := readMutation
	if record, err := t.record(name); err == nil && record.Mode == contexts.Ready {
		read = readReadyMutation
	}
	data, err := read(ctx, dir)
	if err != nil {
		return nil, err
	}
	t.evidence[name] = slices.Clone(data)
	if err := t.readIndex(ctx, dir, name); err != nil {
		return nil, err
	}
	return data, nil
}

func (t *transaction) readIndex(ctx context.Context, dir *directory, name string) error {
	index, err := t.store.readOperationIndex(ctx, dir, name)
	if err == nil {
		if t.indexes == nil {
			t.indexes = map[string][]byte{}
		}
		t.indexes[name] = index
	}
	return err
}

func (t *transaction) OperationIndex(ctx context.Context, name string) ([]byte, error) {
	if err := t.available(ctx); err != nil {
		return nil, err
	}
	if err := t.undamaged(name); err != nil {
		return nil, err
	}
	index, read := t.indexes[name]
	if !read {
		return nil, state("the operation index is read only with the context's mutation evidence")
	}
	return slices.Clone(index), nil
}

func (t *transaction) leaseContext(ctx context.Context, name string) (*directory, error) {
	if err := t.available(ctx); err != nil {
		return nil, err
	}
	if err := t.undamaged(name); err != nil {
		return nil, err
	}
	if dir := t.leases[name]; dir != nil {
		return dir, dir.Verify()
	}
	dir, err := t.contextDirectory(ctx, name)
	if err != nil {
		return nil, err
	}
	hold := kernel.Lock
	if t.shared {
		hold = kernel.LockShared
	}
	if err := hold(dir); err != nil {
		err = t.store.namedBusy(err, name, dir)
		dir.File.Close()
		return nil, err
	}
	if err := t.admitLease(ctx, dir, name); err != nil {
		syscall.Flock(int(dir.File.Fd()), syscall.LOCK_UN)
		dir.File.Close()
		return nil, err
	}
	mode := holderExclusive
	if t.shared {
		mode = holderShared
	}
	t.holders[name] = t.store.recordHolder(holderLeaseLock, mode, name, dir.Identity.Ino)
	t.leases[name] = dir
	return dir, nil
}

// admitLease collects a locked context directory's stages and verifies its
// layout and reservation; only a directory that passes all three is held.
func (t *transaction) admitLease(ctx context.Context, dir *directory, name string) error {
	// A directory the registry does not yet attribute may not be this
	// context's own, so nothing in it is collected.
	record, err := t.record(name)
	if err != nil {
		return err
	}
	if err := verifyReservation(ctx, dir, record); err != nil {
		if record.Mode == contexts.Deleting && reservationMissing(err) {
			return ctx.Err()
		}
		if name != t.deletionScope || !reservationMissing(err) {
			return t.unprovedDeletion(ctx, record, err)
		}
		if record.Mode != contexts.Ready {
			return err
		}
		if err := verifyContextLayout(ctx, dir); err != nil {
			return t.unprovedDeletion(ctx, record, err)
		}
		t.missingReservation = errors.Join(contexts.ErrUnreadableEvidence, reservationDamage(ctx, name, err))
		return nil
	}
	if record.Mode == contexts.Deleting {
		return ctx.Err()
	}
	if record.DirectoryInode != 0 && !t.shared && !t.deferCollection && t.deletionScope != name {
		if err := t.store.collectContextStages(ctx, dir, true); err != nil {
			return err
		}
	}
	if err := verifyContextLayout(ctx, dir); err != nil {
		return t.unprovedDeletion(ctx, record, err)
	}
	return nil
}

type expectedRegistry struct {
	data     []byte
	identity syscall.Stat_t
}

func registryExpectation(ctx context.Context, root *directory, registry contexts.Registry) (*expectedRegistry, error) {
	file, err := kernel.OpenRelative(root, "registry.json", kernel.PathHandle, 0)
	if err != nil {
		return nil, state("registry identity cannot be verified")
	}
	before, err := kernel.StatHandle(file)
	file.Close()
	if err != nil {
		return nil, err
	}
	data, err := readBounded(ctx, root, "registry.json", maxRegistry, true)
	if err != nil {
		return nil, err
	}
	canonical, err := encodeRecord(registry, maxRegistry)
	if err != nil || !bytes.Equal(data, canonical) {
		return nil, state("registry changed during transaction acquisition")
	}
	file, err = kernel.OpenRelative(root, "registry.json", kernel.PathHandle, 0)
	if err != nil {
		return nil, state("registry identity cannot be verified")
	}
	after, err := kernel.StatHandle(file)
	file.Close()
	if err != nil || !kernel.SameFile(before, after) {
		return nil, state("registry was replaced during transaction acquisition")
	}
	return &expectedRegistry{data: data, identity: after}, nil
}

// publishInitialRegistry publishes the first registry into a root that holds
// nothing else. Its complete stage is the recovery artifact init resumes from,
// so every failure after the write keeps it; only a failed write removes what
// it created.
func (s *Store) publishInitialRegistry(ctx context.Context, root *directory, registry contexts.Registry) error {
	data, err := encodeRecord(registry, maxRegistry)
	if err != nil {
		return err
	}
	var name string
	written := false
	for range 16 {
		candidate, err := s.candidate("pending-")
		if err != nil {
			return err
		}
		name = candidate + ".json"
		err = s.writeExclusive(ctx, root, name, data)
		if errors.Is(err, syscall.EEXIST) {
			continue
		}
		if err != nil {
			return err
		}
		written = true
		break
	}
	if !written {
		return state("registry publication exhausted its collision limit")
	}
	pendingIdentity, err := verifyPending(ctx, root, name, data)
	if err != nil {
		return err
	}
	if err := s.checkpoint(ctx, checkpointBeforeRegistryRename); err != nil {
		return err
	}
	if err := root.Verify(); err != nil {
		return err
	}
	file, err := kernel.OpenRelative(root, "registry.json", kernel.PathHandle, 0)
	if file != nil {
		file.Close()
	}
	if !errors.Is(err, syscall.ENOENT) {
		return initialRegistryRecoveryError("initial registry destination unexpectedly exists")
	}
	currentPending, err := verifyPending(ctx, root, name, data)
	if err != nil {
		return err
	}
	if !kernel.SameFile(pendingIdentity, currentPending) {
		return initialRegistryRecoveryError("pending initial registry changed before publication")
	}
	entry, sole, err := soleRootEntry(root)
	if err != nil {
		return initialRegistryRecoveryError("state root cannot be verified before initial registry publication")
	}
	if !sole || entry != name {
		return initialRegistryRecoveryError("state root changed before initial registry publication")
	}
	if err := renameNoReplaceAt(root, name, "registry.json"); err != nil {
		return initialRegistryRecoveryError("initial registry could not be atomically published")
	}
	publishedIdentity, err := verifyPending(ctx, root, "registry.json", data)
	if err != nil || !kernel.SameIdentity(currentPending, publishedIdentity) {
		return uncertainInitialRegistryRecovery()
	}
	if err := s.checkpoint(ctx, checkpointAfterRegistryRename); err != nil {
		return uncertainInitialRegistryRecovery()
	}
	entry, sole, err = soleRootEntry(root)
	if err != nil || !sole || entry != "registry.json" {
		return uncertainInitialRegistryRecovery()
	}
	if err := s.syncDirectory(ctx, root); err != nil {
		return uncertainInitialRegistryRecovery()
	}
	entry, sole, err = soleRootEntry(root)
	if err != nil || !sole || entry != "registry.json" {
		return uncertainInitialRegistryRecovery()
	}
	finalIdentity, err := verifyPending(ctx, root, "registry.json", data)
	if err != nil || !kernel.SameFile(publishedIdentity, finalIdentity) {
		return uncertainInitialRegistryRecovery()
	}
	return nil
}

// replaceRegistry publishes a transaction's registry over the one it read,
// proving right before the rename that the root still holds exactly those
// bytes at that identity. A failure before the rename removes the stage; any
// failure after it leaves the publication uncertain.
func (s *Store) replaceRegistry(ctx context.Context, root *directory, registry contexts.Registry, expected *expectedRegistry, proveReceipts func(context.Context) error) error {
	data, err := encodeRecord(registry, maxRegistry)
	if err != nil {
		return err
	}
	outcome, err := s.publishStage(ctx, root, "registry.json", data, stagedPublication{
		subject: "registry", suffix: ".json", replace: true, immutable: true, bound: maxRegistry,
		renameFailure: "registry could not be atomically published",
		prove: func(ctx context.Context) error {
			if err := root.Verify(); err != nil {
				return err
			}
			current, _, err := readRegistry(ctx, root)
			if err != nil {
				return err
			}
			actual, err := registryExpectation(ctx, root, current)
			if err != nil {
				return err
			}
			if expected == nil || !kernel.SameFile(expected.identity, actual.identity) || !bytes.Equal(expected.data, actual.data) {
				return state("registry was replaced or modified during the transaction")
			}
			return proveReceipts(ctx)
		},
	}, checkpointBeforeRegistryRename, checkpointAfterRegistryRename)
	if outcome == publicationUnknown {
		return uncertainRegistryPublication()
	}
	return err
}

func verifyPending(ctx context.Context, root *directory, name string, data []byte) (syscall.Stat_t, error) {
	file, err := kernel.OpenRelative(root, name, kernel.PathHandle, 0)
	if err != nil {
		return syscall.Stat_t{}, state("pending registry cannot be verified")
	}
	before, err := kernel.StatHandle(file)
	file.Close()
	if err != nil {
		return syscall.Stat_t{}, err
	}
	actual, err := readBounded(ctx, root, name, maxRegistry, true)
	if err != nil || !bytes.Equal(data, actual) {
		return syscall.Stat_t{}, state("pending registry contents changed before publication")
	}
	file, err = kernel.OpenRelative(root, name, kernel.PathHandle, 0)
	if err != nil {
		return syscall.Stat_t{}, state("pending registry cannot be verified")
	}
	after, err := kernel.StatHandle(file)
	file.Close()
	if err != nil || !kernel.SameFile(before, after) {
		return syscall.Stat_t{}, state("pending registry changed during verification")
	}
	return after, nil
}

func (t *transaction) admitCommit(ctx context.Context, registry contexts.Registry) (contexts.Registry, error) {
	if err := t.writable(ctx); err != nil {
		return registry, err
	}
	if err := validateRegistryCandidate(registry); err != nil {
		return registry, err
	}
	if len(t.candidateSelections) == 0 {
		return registry, nil
	}
	registry.Contexts = slices.Clone(registry.Contexts)
	for i := range registry.Contexts {
		record := &registry.Contexts[i]
		if candidate, ok := t.candidateSelections[record.Name]; ok && record.Revision == candidate.revision {
			if record.EnvironmentDirectory != candidate.requestedEnvironment {
				return registry, state("registry selection differs from the supplied Environment directory")
			}
			record.EnvironmentDirectory = candidate.recordedEnvironment
		}
	}
	return registry, nil
}

func (t *transaction) Commit(ctx context.Context, registry contexts.Registry) error {
	registry, err := t.admitCommit(ctx, registry)
	if err != nil {
		return err
	}
	if registry.Version != t.registry.Version || registry.Controller != t.registry.Controller || len(registry.Contexts) != len(t.registry.Contexts) {
		return state("context commit cannot change reserved identities")
	}
	if err := t.refuseRewritten(registry, t.damaged); err != nil {
		return err
	}
	for _, prior := range t.registry.Contexts {
		index := slices.IndexFunc(registry.Contexts, func(next contexts.Record) bool { return next.Name == prior.Name })
		if index < 0 {
			return state("context commit cannot remove identities")
		}
		next := registry.Contexts[index]
		if next == prior {
			continue
		}
		if next.SelectionSequence != prior.SelectionSequence || next.SelectionDigest != prior.SelectionDigest || next.SelectionBase != prior.SelectionBase {
			return state("registry selection history is owned by the selection publication")
		}
		if err := t.checkControllerRecovery(ctx, prior.Name); err != nil {
			return err
		}
		if next.Revision != prior.Revision {
			if err := t.checkControllerPublication(ctx, prior.Name); err != nil {
				return err
			}
		}
		if next.OwnershipID != prior.OwnershipID || next.DirectoryDevice != prior.DirectoryDevice || next.DirectoryInode != prior.DirectoryInode || next.DirectoryBirth != prior.DirectoryBirth || next.SecretStoreType != prior.SecretStoreType {
			return state("context ownership, directory identity or secret implementation cannot change")
		}
		if prior.Revision != "" && next.Revision == "" {
			return state("context replacement cannot discard its selected input")
		}
		if prior.Mode == contexts.Deleting || next.Mode != contexts.Ready {
			return state("context status transition is invalid")
		}
		if next != prior {
			if prior.Mode == contexts.Initializing {
				if err := t.store.removeContextLogs(ctx, next.Name); err != nil {
					return err
				}
				if err := t.store.checkpoint(ctx, checkpointBeforeContextReady); err != nil {
					return err
				}
			}
			dir, held := t.leases[next.Name]
			if !held {
				return state("context publication requires its mutation lease")
			}
			if err := dir.Verify(); err != nil {
				return err
			}
			current, err := readMutation(ctx, dir)
			if err != nil || !bytes.Equal(current, t.evidence[next.Name]) {
				return state("context mutation evidence changed before publication")
			}
			if next.Revision != "" {
				if _, err := readSnapshot(ctx, t.root, next); err != nil {
					return err
				}
			}
			if prior.Mode == contexts.Initializing {
				remaining := maxContextEntries
				if err := t.store.walkContextTree(ctx, dir, "", syncContextTree, &remaining); err != nil {
					return err
				}
				if err := t.store.syncDirectory(ctx, t.container); err != nil {
					return err
				}
			}
		}
	}
	if err := t.verifyLeasedMappings(ctx); err != nil {
		return err
	}
	mappings, err := t.proveRewritten(ctx, registry)
	if err != nil {
		return err
	}
	if err := t.recordSelections(ctx, &registry); err != nil {
		return err
	}
	if err := t.save(ctx, registry); err != nil {
		return err
	}
	t.mappings = mappings
	t.committed = true
	return t.cleanPublished(ctx, registry)
}

func (t *transaction) cleanPublished(ctx context.Context, registry contexts.Registry) error {
	for _, record := range registry.Contexts {
		if err := t.collectRevisions(ctx, record.Name); err != nil {
			return state("context was published, but input revision cleanup is incomplete; inspect the context before retrying")
		}
		if err := t.prunePublishedSelections(ctx, record); err != nil {
			return state("context was published, but selection history cleanup is incomplete; inspect the context before retrying")
		}
	}
	return nil
}

func (t *transaction) proveRewritten(ctx context.Context, registry contexts.Registry) (provenMappings, error) {
	mappings, damaged, err := proveMappings(ctx, t.root, registry, "", t.mappings, t.leases)
	if err != nil {
		return nil, err
	}
	if err := t.refuseRewritten(registry, damaged); err != nil {
		return nil, err
	}
	t.damaged = damaged
	return mappings, nil
}

func (t *transaction) refuseRewritten(registry contexts.Registry, damaged map[string]contexts.Damage) error {
	for _, next := range registry.Contexts {
		if prior, err := t.record(next.Name); err == nil && prior != next {
			if err := refuseDamage(damaged, next.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *transaction) verifyLeasedMappings(ctx context.Context) error {
	for name, dir := range t.leases {
		if err := verifyContextLayout(ctx, dir); err != nil {
			return err
		}
		current, err := readMutation(ctx, dir)
		if err != nil || !bytes.Equal(current, t.evidence[name]) {
			return state("context mutation evidence changed before publication")
		}
	}
	return nil
}

func blobName(index int) string {
	const digits = "0123456789"
	name := []byte("file-0000")
	for n := len(name) - 1; n >= 5; n-- {
		name[n] = digits[index%10]
		index /= 10
	}
	return string(name)
}

func revisionEntries(dir *directory, prefix, suffix string) ([]string, error) {
	names, err := kernel.DirectoryNames(dir, maxRevisions)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		candidate := name
		if suffix != "" {
			if filepath.Ext(name) != suffix {
				return nil, state("retained state contains an unknown entry")
			}
			candidate = name[:len(name)-len(suffix)]
		}
		if prefix == "rev-" && !revisionDirectoryEntry(candidate) || prefix != "rev-" && !identifier(candidate, prefix) {
			return nil, state("retained state contains an unknown entry")
		}
	}
	slices.Sort(names)
	return names, nil
}
