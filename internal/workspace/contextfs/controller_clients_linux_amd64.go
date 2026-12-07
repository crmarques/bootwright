//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
)

// ClientArea opens a content-addressed tool closure for publication.
// A durable reservation precedes directory creation and attribution. An
// interrupted reservation may adopt only an empty directory. Sealed areas
// reopen read-only.
func (t *lifecycleTransaction) ClientArea(ctx context.Context, id string) (prerequisites.BundleArea, error) {
	if err := t.base.available(ctx); err != nil {
		return nil, err
	}
	if reader := t.areas.find(id); reader != nil {
		switch t.clientAreaMode(reader.reservation) {
		case "sealed":
			return reader, nil
		case retiringArea:
			return nil, kernel.Busy("controller client area is being retired")
		case "attributed":
			if writer := t.areas.writer(id); writer != nil {
				return writer, nil
			}
			writer, err := reader.openForPublication(ctx)
			if err != nil {
				return nil, err
			}
			if err := t.takeoverClientArea(ctx, writer); err != nil {
				return nil, errors.Join(err, kernel.LockShared(reader.dir))
			}
			t.trackClientArea(writer)
			return writer, nil
		default:
			return nil, state("controller client area attribution changed")
		}
	}
	if !validControllerDigest(id) {
		return nil, state("controller client area identity is invalid")
	}
	if t.stored.data == nil || !t.controller.Prepared {
		return nil, controllerFailure("controller.identity", "this host has no completed controller setup", completeSetup)
	}
	index := slices.IndexFunc(t.stored.bundles, func(item controllerBundleReservation) bool { return item.ID == id })
	// A closure whose area is being retired, or that finds the bound held,
	// first lets retirement finish and free what no binding names.
	if index < 0 || t.stored.bundles[index].Mode == retiringArea {
		if err := t.retire(ctx, cloneControllerState(t.stored.value), id, len(t.stored.bundles) >= maxControllerBundles); err != nil {
			return nil, err
		}
		index = slices.IndexFunc(t.stored.bundles, func(item controllerBundleReservation) bool { return item.ID == id })
	}
	interrupted := index >= 0 && t.stored.bundles[index].Mode == "reserved"
	needsAttribution := index < 0 || t.stored.bundles[index].DirectoryInode == 0
	if needsAttribution {
		if err := t.attributeClientArea(ctx, id, index < 0, interrupted); err != nil {
			return nil, err
		}
	}
	area, err := openControllerBundle(ctx, t.base.store, t.base.root, t.base.registry, t.stored, id, t.active, index < 0 || t.stored.bundles[index].Mode != "sealed", t.guard)
	if err != nil || area == nil {
		if err == nil {
			err = state("controller client area is not reserved")
		}
		return nil, err
	}
	if area.reservation.Mode == "attributed" && !needsAttribution {
		if err := t.takeoverClientArea(ctx, area); err != nil {
			area.close()
			return nil, err
		}
	}
	t.trackClientArea(area)
	return area, nil
}

func (t *lifecycleTransaction) trackClientArea(area *controllerBundleArea) {
	area.canWrite = func() bool {
		current := t.currentClientArea(area.reservation)
		return current.Mode == "attributed" && current.Owner != nil && *current.Owner == *t.toolAreaOwner()
	}
	area.sealed = func() bool {
		mode := t.clientAreaMode(area.reservation)
		return mode == "sealed" || mode == retiringArea
	}
	t.areas.keep(area)
}

func (t *lifecycleTransaction) toolAreaOwner() *toolAreaOwner {
	return &toolAreaOwner{Context: t.identity.Name, OwnershipID: t.identity.OwnershipID}
}

func (t *lifecycleTransaction) clientAreaMode(reservation controllerBundleReservation) string {
	return t.currentClientArea(reservation).Mode
}

func (t *lifecycleTransaction) currentClientArea(reservation controllerBundleReservation) controllerBundleReservation {
	for _, current := range t.current.Load().bundles {
		if current.ID == reservation.ID && current.DirectoryDevice == reservation.DirectoryDevice && current.DirectoryInode == reservation.DirectoryInode && current.DirectoryBirth == reservation.DirectoryBirth {
			return current
		}
	}
	return controllerBundleReservation{}
}

func (t *lifecycleTransaction) takeoverClientArea(ctx context.Context, area *controllerBundleArea) error {
	next := slices.Clone(t.stored.bundles)
	index := slices.IndexFunc(next, func(item controllerBundleReservation) bool { return item.ID == area.reservation.ID })
	if index < 0 || next[index].Mode != "attributed" ||
		!recordedDirectory(area.dir, next[index].DirectoryInode, next[index].DirectoryBirth) {
		return state("controller client area changed before its takeover")
	}
	owner := t.toolAreaOwner()
	if next[index].Owner != nil && *next[index].Owner == *owner {
		return nil
	}
	next[index].Owner = owner
	if err := t.publishControllerState(ctx, cloneControllerState(t.stored.value), next, applyRetry(t.identity.Name), partToolAreas, checkpointBeforeClientAreaTakeover); err != nil {
		return err
	}
	area.reservation = next[index]
	return nil
}

// clientBoundFailure refuses a controller stage whose client closure finds the
// host's bound held after retirement: every area is a binding's or an
// unfinished stage's.
func (t *lifecycleTransaction) clientBoundFailure() error {
	var held []string
	for _, area := range t.stored.bundles {
		if area.Mode == retiringArea {
			continue
		}
		var owners []string
		if area.Owner.valid() {
			owners = append(owners, area.Owner.Context)
		}
		for _, binding := range t.stored.value.Bindings {
			if binding.Tools == area.ID {
				owners = append(owners, binding.Context)
			}
		}
		held = append(held, area.ID+" ("+strings.Join(owners, ", ")+")")
	}
	return controllerFailure("controller.conflict", "this host already holds the "+strconv.Itoa(maxControllerBundles)+" tool areas it may hold: "+strings.Join(held, "; "),
		clientBoundRemedy)
}

const clientBoundRemedy = "rerun a named owner's controller stage to complete or replace its unfinished tool area, delete an owner you no longer need with bootwright context delete --name <name> --purge, or run this context's controller stage on another controller host"

// attributeClientArea publishes the reservation, then creates the directory,
// then records its physical identity. The record is durable before the
// directory exists, so a crash leaves this store's own recognizable intent
// rather than an orphan no publication can explain.
func (t *lifecycleTransaction) attributeClientArea(ctx context.Context, id string, fresh, interrupted bool) error {
	if _, err := directoryBirthOf(t.base.root); err != nil {
		return err
	}
	if fresh {
		if len(t.stored.bundles) >= maxControllerBundles {
			return t.clientBoundFailure()
		}
		next := append(slices.Clone(t.stored.bundles), controllerBundleReservation{ID: id, Mode: "reserved", Owner: t.toolAreaOwner()})
		slices.SortFunc(next, func(x, y controllerBundleReservation) int { return strings.Compare(x.ID, y.ID) })
		if err := t.publishControllerState(ctx, cloneControllerState(t.stored.value), next, applyRetry(t.identity.Name), partToolAreas, checkpointBeforeClientAreaReservation); err != nil {
			return err
		}
	}
	owner, err := openControllerDirectory(t.base.root, t.base.registry)
	if err != nil {
		return err
	}
	defer owner.Close()
	parent, err := t.base.store.ensureDirectory(ctx, owner, toolAreasName)
	if err != nil {
		return err
	}
	defer parent.File.Close()
	var identity syscall.Stat_t
	var birth string
	switch existing, err := kernel.OpenDirectory(parent, id); {
	case err == nil:
		defer existing.Close()
		if err := kernel.Lock(existing); err != nil {
			return err
		}
		entries, listErr := kernel.DirectoryNames(existing, 1)
		identity = existing.Identity
		birth, err = directoryBirthOf(existing)
		if err != nil {
			return err
		}
		if listErr != nil {
			return listErr
		}
		if !fresh && !interrupted || len(entries) != 0 {
			return state("existing controller client area cannot be adopted")
		}
		if err := existing.Verify(); err != nil {
			return err
		}
	case !errors.Is(err, syscall.ENOENT):
		return err
	default:
		dir, err := t.base.store.newDirectory(ctx, parent, id)
		if err != nil {
			return err
		}
		defer dir.Close()
		if err := kernel.Lock(dir); err != nil {
			return err
		}
		identity = dir.Identity
		birth, err = t.base.store.newDirectoryBirth(ctx, dir)
		if err != nil {
			return err
		}
		if err := t.base.store.checkpoint(ctx, checkpointAfterClientAreaDirectory); err != nil {
			return err
		}
		if err := dir.Verify(); err != nil {
			return err
		}
	}
	next := slices.Clone(t.stored.bundles)
	index := slices.IndexFunc(next, func(item controllerBundleReservation) bool { return item.ID == id })
	if index < 0 {
		return state("controller client area reservation was lost before attribution")
	}
	next[index] = controllerBundleReservation{ID: id, Mode: "attributed", DirectoryDevice: uint64(identity.Dev), DirectoryInode: identity.Ino, DirectoryBirth: birth, Owner: t.toolAreaOwner()}
	return t.publishControllerState(ctx, cloneControllerState(t.stored.value), next, applyRetry(t.identity.Name), partToolAreas, checkpointBeforeClientAreaAttribution)
}

// SealClientArea makes the published closure immutable and records it as the
// one this context's binding last published. Sealing verifies and syncs the
// complete tree first, so a sealed area is durable evidence rather than a
// claim about files that may still be in flight.
func (t *lifecycleTransaction) SealClientArea(ctx context.Context, id string) error {
	if err := t.base.available(ctx); err != nil {
		return err
	}
	index := slices.IndexFunc(t.stored.bundles, func(item controllerBundleReservation) bool { return item.ID == id })
	if index < 0 || t.stored.bundles[index].DirectoryInode == 0 {
		return state("controller client area is not attributed")
	}
	next := slices.Clone(t.stored.bundles)
	if next[index].Mode != "sealed" {
		area := t.areas.writer(id)
		if area == nil {
			return state("controller client area is not open for publication in this operation")
		}
		if err := area.sync(ctx); err != nil {
			return err
		}
		next[index].Mode = "sealed"
		next[index].Owner = nil
	}
	value := cloneControllerState(t.stored.value)
	bound := slices.IndexFunc(value.Bindings, func(binding prerequisites.ControllerBinding) bool { return binding.Context == t.identity.Name })
	if bound >= 0 {
		value.Bindings[bound].Tools = id
	}
	if next[index].Mode == t.stored.bundles[index].Mode && (bound < 0 || t.stored.value.Bindings[bound].Tools == id) {
		return nil
	}
	if err := t.publishControllerState(ctx, value, next, applyRetry(t.identity.Name), partToolAreas, checkpointBeforeClientAreaSealing); err != nil {
		return err
	}
	if area := t.areas.writer(id); area != nil {
		return kernel.LockShared(area.dir)
	}
	return nil
}

func (t *lifecycleTransaction) openArea(id string) *controllerBundleArea {
	return t.areas.find(id)
}

// RetainDependencies records the tool sources a controller stage resolved
// before it installs anything: the immutable acquisition identities every
// later inspection recovers a closure from.
func (t *lifecycleTransaction) RetainDependencies(ctx context.Context, sources []prerequisites.DependencySource) error {
	if err := t.base.available(ctx); err != nil {
		return err
	}
	if t.stored.data == nil || !t.controller.Prepared {
		return controllerFailure("controller.identity", "this host has no completed controller setup", completeSetup)
	}
	value, err := retainToolSources(cloneControllerState(t.stored.value), sources)
	if err != nil {
		return err
	}
	return t.publishControllerState(ctx, value, t.stored.bundles, applyRetry(t.identity.Name), partToolSources, checkpointBeforeRetainedDependencies)
}

func retainToolSources(value prerequisites.HostState, sources []prerequisites.DependencySource) (prerequisites.HostState, error) {
	merged := make(map[string]prerequisites.DependencySource, len(value.ToolSources)+len(sources))
	for _, source := range slices.Concat(value.ToolSources, sources) {
		if prior, exists := merged[source.ID]; exists && prior != source {
			return prerequisites.HostState{}, state("a retained controller dependency source cannot be replaced")
		}
		merged[source.ID] = source
	}
	if len(merged) > maxControllerToolSources {
		return prerequisites.HostState{}, controllerFailure("controller.conflict", "this host already retains the "+strconv.Itoa(maxControllerToolSources)+" tool source identities it may hold, so this closure's sources have no room", toolSourcesRemedy)
	}
	value.ToolSources = slices.SortedFunc(maps.Values(merged), func(x, y prerequisites.DependencySource) int {
		return strings.Compare(x.ID, y.ID)
	})
	return value, nil
}
