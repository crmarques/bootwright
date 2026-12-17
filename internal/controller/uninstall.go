package controller

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/workspace"
)

func blockedDiagnostic(message, remediation string) diagnostics.Diagnostic {
	return diagnostics.Diagnostic{Severity: "error", Code: blockedCode, Message: message, Remediation: remediation}
}

// inspectRemoval reads everything uninstall would remove and refuses before
// any effect (CONTROLLER-29, CONTROLLER-43, CONTROLLER-44). With discard it
// admits the store entries this build cannot read (CONTROLLER-46).
func (h *Host) inspectRemoval(ctx context.Context, discard bool) (Changes, error) {
	p := Changes{Remove: true}
	var blocked diagnostics.Failure
	for _, dir := range []string{h.roots.staging, h.roots.hosted, h.roots.images} {
		exists, err := h.hostRoot(dir)
		if err != nil {
			blocked.Diagnostics = append(blocked.Diagnostics, unsafeRoot(dir))
			continue
		}
		if !exists {
			continue
		}
		if dir == h.roots.images {
			entries, err := os.ReadDir(dir)
			if err != nil {
				blocked.Diagnostics = append(blocked.Diagnostics, unsafeRoot(dir))
				continue
			}
			for _, entry := range entries {
				blocked.Diagnostics = append(blocked.Diagnostics, blockedDiagnostic(
					"The guest disk path "+filepath.Join(dir, entry.Name())+" remains, which no removal took back and which may hold data.",
					"Destroy the context that owns it, or review and remove it by hand, "+uninstallAgain+"."))
			}
			if len(entries) > 0 {
				continue
			}
		}
		p.Directories = append(p.Directories, dir)
	}
	for _, dir := range []string{h.store.Root, h.logs} {
		exists, err := h.directory(dir, false)
		if err != nil {
			return p, err
		}
		if exists {
			p.Directories = append(p.Directories, dir)
		}
	}
	if err := h.inspectUnits(&p); err != nil {
		return p, err
	}
	if len(blocked.Diagnostics) > 0 {
		return p, &blocked
	}
	if p.Empty() {
		return p, nil
	}
	if discard {
		review, err := h.store.ReviewDiscard()
		if err != nil {
			return p, err
		}
		p.Discard = &review
	} else if err := h.store.CanUninstall(); err != nil {
		return p, err
	}
	for _, dir := range p.Directories {
		if err := oneDevice(dir); err != nil {
			return p, err
		}
	}
	objects, err := h.ownedObjects(ctx)
	if err != nil {
		return p, err
	}
	if p.Discard != nil {
		objects = slices.DeleteFunc(objects, func(object string) bool { return discardedTimer(*p.Discard, object) })
	}
	if len(objects) > 0 {
		return p, ownedRefusal(objects)
	}
	if slices.Contains(p.Directories, h.store.Root) {
		if p.Packages, err = h.removablePackages(ctx); err != nil {
			return p, err
		}
	}
	return p, nil
}

// discardedTimer admits the sync instances of a discarded context, which the
// discard itself disables before any removal.
func discardedTimer(review workspace.Discard, object string) bool {
	unit, ok := strings.CutPrefix(object, "systemd unit bootwright-sync@")
	if !ok {
		return false
	}
	name, ok := strings.CutSuffix(unit, ".timer")
	if !ok {
		name, ok = strings.CutSuffix(unit, ".service")
	}
	return ok && slices.Contains(review.SyncTimers, name)
}

func unsafeRoot(dir string) diagnostics.Diagnostic {
	return blockedDiagnostic("The directory "+dir+" is not a root-owned directory that no group or other may write, or it is a link.",
		"Repair its ownership and mode, or remove it by hand after review, "+uninstallAgain+".")
}

// hostRoot proves a fixed root that carries no marker file: a missing parent
// means the root is absent too.
func (h *Host) hostRoot(path string) (bool, error) {
	parent := filepath.Dir(path)
	if _, err := os.Lstat(parent); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if _, err := h.guard.Walk(parent); err != nil {
		return false, foreign
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.IsDir() || h.guard.AdmitsInfo(info) != nativefs.Admitted {
		return false, foreign
	}
	return true, nil
}

func device(path string) (uint64, bool) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return stat.Dev, true
}

// oneDevice refuses a root that is a mount point or holds one, so that a
// whole-tree removal never reaches another filesystem.
func oneDevice(root string) error {
	want, ok := device(filepath.Dir(root))
	refusal := diagnostics.NewFailureWithRemediation(blockedCode, "The directory "+root+" is or holds a mount point.", "",
		"Unmount what is mounted there, "+uninstallAgain+".")
	if got, ok2 := device(root); !ok || !ok2 || got != want {
		return refusal
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return refusal
		}
		if entry.IsDir() {
			if got, ok := device(path); !ok || got != want {
				return refusal
			}
		}
		return nil
	})
}

// uninstall proves the reviewed host again under the same lock, then
// removes packages, units and roots, and reads back their absence. A
// discard holds every context lock from its recheck until the store is gone.
func (h *Host) uninstall(ctx context.Context, p Changes) error {
	again, err := h.inspectRemoval(ctx, p.Discard != nil)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(again, p) {
		return diagnostics.NewFailureWithRemediation(blockedCode, "The controller changed after the review.", "",
			"Run bootwright controller uninstall again and review the new plan.")
	}
	if p.Discard != nil {
		release, err := h.store.HoldDiscarded(*p.Discard)
		if err != nil {
			return err
		}
		defer release()
		for _, name := range p.Discard.Contexts {
			if err = h.SyncTimers(ctx, name, nil); err != nil {
				return err
			}
		}
	}
	logged := slices.Contains(p.Directories, h.logs)
	if logged {
		if err = h.Log(ctx, "uninstall", "started"); err != nil {
			return err
		}
	}
	if err = h.removePackages(ctx, p.Packages, logged); err != nil {
		return err
	}
	if err = h.writeUnits(ctx, p); err != nil {
		return err
	}
	for _, dir := range p.Directories {
		if err = os.RemoveAll(dir); err != nil {
			return err
		}
	}
	return h.readBack(p)
}

func (h *Host) readBack(p Changes) error {
	var remains []string
	for _, unit := range p.Units {
		remains = append(remains, filepath.Join(h.units, unit))
	}
	remains = append(remains, p.Directories...)
	var failed diagnostics.Failure
	for _, path := range remains {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			failed.Diagnostics = append(failed.Diagnostics, diagnostics.Diagnostic{Severity: "error", Code: incompleteCode,
				Message: path + " remains after the removal.", Remediation: "Review what holds it, " + uninstallAgain + "."})
		}
	}
	if len(failed.Diagnostics) > 0 {
		return &failed
	}
	return nil
}
