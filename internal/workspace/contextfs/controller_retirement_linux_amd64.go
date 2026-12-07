//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"syscall"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// retireToolAreas publishes each retirement before removing the directory.
func (t *transaction) retireToolAreas(ctx context.Context, stored controllerStored, value prerequisites.HostState, ending *toolAreaOwner, keep func(string) bool, retireSealed bool, retry string) (controllerStored, error) {
	named := map[string]bool{}
	for _, binding := range value.Bindings {
		named[binding.Tools] = true
	}
	areas := slices.Clone(stored.bundles)
	retiring := false
	for index, area := range areas {
		if area.Mode == retiringArea {
			retiring = true
			continue
		}
		if named[area.ID] || keep != nil && keep(area.ID) {
			continue
		}
		if area.Mode == "sealed" {
			if !retireSealed {
				continue
			}
		} else if t.liveToolAreaOwner(area.Owner) && *area.Owner != *ending {
			continue
		}
		if area.Mode == "reserved" {
			var err error
			area, err = t.proveInterruptedToolArea(area)
			if err != nil {
				return stored, err
			}
			area.EmptyOnly = true
		}
		area.Mode = retiringArea
		areas[index] = area
		retiring = true
	}
	data, err := encodeControllerRecord(value, areas, partToolAreas)
	if err != nil {
		return stored, err
	}
	if !bytes.Equal(data, stored.data) {
		if err := t.store.checkpoint(ctx, checkpointBeforeToolAreaRetiring); err != nil {
			return stored, err
		}
		if stored, err = t.publishToolAreas(ctx, stored, value, areas, retry); err != nil {
			return stored, err
		}
	}
	if !retiring {
		return stored, nil
	}
	if err := t.removeRetiringAreas(ctx, stored.bundles); err != nil {
		return stored, err
	}
	kept := slices.DeleteFunc(slices.Clone(stored.bundles), func(area controllerBundleReservation) bool { return area.Mode == retiringArea })
	if err := t.store.checkpoint(ctx, checkpointBeforeToolAreaRelease); err != nil {
		return stored, err
	}
	return t.publishToolAreas(ctx, stored, stored.value, kept, retry)
}

func (t *transaction) liveToolAreaOwner(owner *toolAreaOwner) bool {
	if owner == nil {
		return false
	}
	return slices.ContainsFunc(t.registry.Contexts, func(record contexts.Record) bool {
		return record.Name == owner.Context && record.OwnershipID == owner.OwnershipID && record.Mode != contexts.Deleting
	})
}

// A reserved area can survive a crash after mkdir but before attribution.
// In that case only a private empty directory can be attributed for retirement.
func (t *transaction) proveInterruptedToolArea(area controllerBundleReservation) (controllerBundleReservation, error) {
	owner, err := openControllerDirectory(t.root, t.registry)
	if err != nil {
		return area, err
	}
	defer owner.Close()
	parent, err := kernel.OpenDirectory(owner, toolAreasName)
	if errors.Is(err, syscall.ENOENT) {
		return area, nil
	}
	if err != nil {
		return area, err
	}
	defer parent.Close()
	dir, err := kernel.OpenDirectory(parent, area.ID)
	if errors.Is(err, syscall.ENOENT) {
		return area, nil
	}
	if err != nil {
		return area, err
	}
	defer dir.Close()
	if err := kernel.Lock(dir); err != nil {
		return area, err
	}
	entries, err := kernel.DirectoryNames(dir, 1)
	if err != nil || len(entries) != 0 {
		return area, state("interrupted controller tool area is not proved empty")
	}
	birth, err := directoryBirthOf(dir)
	if err != nil {
		return area, err
	}
	area.DirectoryDevice, area.DirectoryInode = uint64(dir.Identity.Dev), dir.Identity.Ino
	area.DirectoryBirth = birth
	return area, nil
}

func (t *transaction) publishToolAreas(ctx context.Context, stored controllerStored, value prerequisites.HostState, areas []controllerBundleReservation, retry string) (controllerStored, error) {
	if err := validateControllerState(value, areas); err != nil {
		return stored, err
	}
	data, err := encodeControllerRecord(value, areas, partToolAreas)
	if err != nil {
		return stored, err
	}
	dir, err := openControllerDirectory(t.root, t.registry)
	if err != nil {
		return stored, err
	}
	defer dir.Close()
	if _, err := t.store.replaceControllerRecord(ctx, dir, stored, data, retry); err != nil {
		return stored, err
	}
	return readControllerStored(ctx, t.root, t.registry)
}

// removeRetiringAreas removes each retiring area's directory, proving it is
// still the attributed one, and syncs the parent once they are gone.
func (t *transaction) removeRetiringAreas(ctx context.Context, areas []controllerBundleReservation) error {
	owner, err := openControllerDirectory(t.root, t.registry)
	if err != nil {
		return err
	}
	defer owner.Close()
	parent, err := kernel.OpenDirectory(owner, toolAreasName)
	if errors.Is(err, syscall.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	defer parent.File.Close()
	for _, area := range areas {
		if area.Mode != retiringArea {
			continue
		}
		if err := t.store.checkpoint(ctx, checkpointBeforeToolAreaRemoval); err != nil {
			return err
		}
		stat, err := listedEntry(parent, area.ID)
		if errors.Is(err, syscall.ENOENT) {
			continue
		}
		if err != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFDIR || !kernel.RecordedDirectory(stat, parent.Identity, area.DirectoryInode) {
			return state("retiring controller tool area directory was replaced")
		}
		held, err := kernel.OpenDirectory(parent, area.ID)
		if err != nil {
			return err
		}
		defer held.File.Close()
		if held.Identity.Ino != stat.Ino || held.Identity.Dev != stat.Dev || !recordedDirectory(held, area.DirectoryInode, area.DirectoryBirth) {
			return state("retiring controller tool area directory was replaced before its lease")
		}
		if err := kernel.Lock(held); err != nil {
			return err
		}
		defer syscall.Flock(int(held.File.Fd()), syscall.LOCK_UN)
		if !area.EmptyOnly {
			remaining := maxBundleEntries
			if err := emptySetupTree(ctx, parent, area.ID, stat, parent.Identity, 0, &remaining); err != nil {
				return err
			}
		}
		if err := unlinkVerified(parent, area.ID, held.Identity, true); err != nil {
			return err
		}
	}
	return t.store.syncDirectory(ctx, parent)
}

// RetireToolAreas ends a successful controller stage: this context's binding
// names current, the area the stage proved, or nothing when it selects no
// tool, and every sealed area no binding names is retired. An area an earlier
// attempt published whole but never sealed is sealed first. Areas this
// operation holds open stay.
func (t *lifecycleTransaction) RetireToolAreas(ctx context.Context, current string) error {
	if err := t.base.available(ctx); err != nil {
		return err
	}
	if t.stored.data == nil || !t.controller.Prepared {
		return controllerFailure("controller.identity", "this host has no completed controller setup", completeSetup)
	}
	value := cloneControllerState(t.stored.value)
	if current != "" {
		index := slices.IndexFunc(t.stored.bundles, func(item controllerBundleReservation) bool { return item.ID == current })
		if index < 0 || t.stored.bundles[index].Mode == retiringArea || t.stored.bundles[index].DirectoryInode == 0 {
			return state("controller client area is not published")
		}
		if t.stored.bundles[index].Mode != "sealed" && t.areas.writer(current) == nil {
			if _, err := t.ClientArea(ctx, current); err != nil {
				return err
			}
		}
		if err := t.SealClientArea(ctx, current); err != nil {
			return err
		}
		value = cloneControllerState(t.stored.value)
	} else if bound := slices.IndexFunc(value.Bindings, func(binding prerequisites.ControllerBinding) bool { return binding.Context == t.identity.Name }); bound >= 0 {
		value.Bindings[bound].Tools = ""
	}
	return t.retire(ctx, value, current, true)
}

func (t *lifecycleTransaction) retire(ctx context.Context, value prerequisites.HostState, current string, retireSealed bool) error {
	keep := func(id string) bool { return id == current || t.openArea(id) != nil }
	stored, err := t.base.retireToolAreas(ctx, t.stored, value, t.toolAreaOwner(), keep, retireSealed, applyRetry(t.identity.Name))
	if !slices.Equal(stored.data, t.stored.data) {
		t.stored = stored
		t.controller.State = cloneControllerState(stored.value)
		t.controller.Areas = heldAreas(stored.bundles)
	}
	return err
}
