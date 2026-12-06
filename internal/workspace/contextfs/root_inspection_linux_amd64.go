//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
)

var _ prerequisites.StateRootInspector = (*Store)(nil)

// InspectStateRoot looks at the state root as a setup dry run may: without
// privilege, without reading a record unless this process owns the root, and
// without creating, repairing or changing anything. It reports a root this
// build cannot use with the refusal every store command would give it.
func (s *Store) InspectStateRoot(ctx context.Context) (prerequisites.StateRootInspection, error) {
	if err := ctx.Err(); err != nil {
		return prerequisites.StateRootInspection{}, err
	}
	path, err := s.rootPath()
	if err != nil {
		return prerequisites.StateRootInspection{}, err
	}
	uid, gid := uint32(0), uint32(0)
	if s.options.Owner != nil {
		if s.options.Root == "" {
			return prerequisites.StateRootInspection{}, state("test ownership requires an isolated explicit root")
		}
		uid, gid = s.options.Owner.UID, s.options.Owner.GID
	}
	owner := uint32(os.Geteuid()) == uid && uint32(os.Getegid()) == gid
	return s.inspectStateRoot(ctx, path, uid, gid, owner)
}

// inspectStateRoot judges the root at path for an owner uid:gid. Only the
// owner may list a private root, so for any other process a root of the right
// type, owner, mode and filesystem is as far as the inspection can see, and
// setup verifies its contents.
func (s *Store) inspectStateRoot(ctx context.Context, path string, uid, gid uint32, owner bool) (prerequisites.StateRootInspection, error) {
	inspection := prerequisites.StateRootInspection{Required: "a directory owned by " + ownerText(uid, gid) + " with mode 0700 on a local filesystem"}
	stat, filesystem, err := statStateRoot(path)
	switch {
	case errors.Is(err, syscall.ENOENT):
		if name, refusal := s.persistentRoot(path, filesystem.Type); refusal != nil {
			inspection.Observed, inspection.Status, inspection.Refusal = "absent, beneath a directory on "+name, "not-ready", refusal
			return inspection, nil
		}
		inspection.Observed, inspection.Status = "absent; setup creates it", "ready"
		return inspection, nil
	case errors.Is(err, syscall.EACCES):
		inspection.Observed, inspection.Status = "not inspectable without privilege; setup verifies it", "unverified"
		return inspection, nil
	case err != nil:
		inspection.Observed, inspection.Status, inspection.Refusal = "behind a path every store command refuses to open", "not-ready", safeError(err)
		return inspection, nil
	}
	if !kernel.Private(stat, syscall.S_IFDIR, uid, gid) {
		inspection.Observed, inspection.Status = kernel.FileKind(stat.Mode)+" owned by "+ownerText(stat.Uid, stat.Gid)+" with mode "+modeText(stat.Mode), "not-ready"
		inspection.Refusal = refusedRoot(path, stat, uid, gid)
		return inspection, nil
	}
	if !kernel.LocalFilesystem(filesystem.Type) {
		inspection.Observed, inspection.Status = "not on a qualified local filesystem", "not-ready"
		inspection.Refusal = state("state filesystem is not qualified for private durable storage")
		return inspection, nil
	}
	if name, refusal := s.persistentRoot(path, filesystem.Type); refusal != nil {
		inspection.Observed, inspection.Status, inspection.Refusal = "on "+name, "not-ready", refusal
		return inspection, nil
	}
	held := ownerText(stat.Uid, stat.Gid) + " " + modeText(stat.Mode)
	if !owner {
		inspection.Observed, inspection.Status = held+"; setup verifies its contents", "ready"
		return inspection, nil
	}
	if _, _, err := s.View(ctx); err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return prerequisites.StateRootInspection{}, canceled
		}
		inspection.Observed, inspection.Status, inspection.Refusal = held+" holding state this build cannot read", "not-ready", err
		return inspection, nil
	}
	inspection.Observed, inspection.Status = held, "ready"
	return inspection, nil
}

// statStateRoot reads the root as the store opens it: every ancestor without
// following a link and on a qualified filesystem, then the root itself by a
// path handle that needs only search permission on its parent. It does not
// refuse a root that is a mount point, which the store accepts. For an absent
// root it reports the parent's filesystem, where setup would create it.
func statStateRoot(path string) (syscall.Stat_t, syscall.Statfs_t, error) {
	var stat syscall.Stat_t
	var filesystem syscall.Statfs_t
	parent, err := kernel.WalkAbsolute(filepath.Dir(path), nil)
	if err != nil {
		return stat, filesystem, err
	}
	defer parent.Close()
	if err := kernel.QualifiedFileSystem(parent); err != nil {
		return stat, filesystem, err
	}
	if syscall.Fstatfs(int(parent.Fd()), &filesystem) != nil {
		filesystem.Type = 0
	}
	fd, err := syscall.Openat(int(parent.Fd()), filepath.Base(path), kernel.PathHandle|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return stat, filesystem, err
	}
	defer syscall.Close(fd)
	if err := syscall.Fstat(fd, &stat); err != nil {
		return stat, filesystem, err
	}
	if syscall.Fstatfs(fd, &filesystem) != nil {
		filesystem.Type = 0
	}
	return stat, filesystem, nil
}
