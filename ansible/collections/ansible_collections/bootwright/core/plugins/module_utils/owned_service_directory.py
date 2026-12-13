"""Publish a hosted service directory with its ownership proof already in place."""

from __future__ import annotations

from contextlib import ExitStack
import ctypes
import errno
import json
import os
import re
import secrets
import stat

from ansible_collections.bootwright.core.plugins.module_utils import atomic_publish, hosted_area, private_files, service_claims


RENAME_NOREPLACE = 1
MANIFEST_FILES = 128
MANIFEST_DIRECTORIES = 512
MANIFEST_RECORD = ".bootwright-manifest"
MANIFEST_STAGE = ".bootwright-manifest-stage-"
MANIFEST_RECORD_LIMIT = 65536


class ForeignEntry(service_claims.Refused):
    """The directory holds an entry its manifest does not name as that kind."""


def rename_exclusive(parent, stage, name):
    """Publish the staged directory with no replacement on a Linux host."""
    library = ctypes.CDLL(None, use_errno=True)
    try:
        renameat2 = library.renameat2
    except AttributeError:
        raise OSError(errno.ENOSYS, "directory publication requires renameat2") from None
    renameat2.argtypes = (ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_char_p, ctypes.c_uint)
    renameat2.restype = ctypes.c_int
    if renameat2(parent, os.fsencode(stage), parent, os.fsencode(name), RENAME_NOREPLACE) != 0:
        number = ctypes.get_errno()
        raise OSError(number, os.strerror(number))


def proved(parent, name, claim, owner=0):
    """Return the owner proof for a present directory and None for an absent name."""
    try:
        directory = os.open(name, hosted_area.FLAGS, dir_fd=parent)
    except FileNotFoundError:
        return None
    try:
        info = os.fstat(directory)
        return info.st_uid == owner and stat.S_IMODE(info.st_mode) == claim.mode and service_claims.owns_root(directory, claim)
    finally:
        os.close(directory)


def publish(parent, name, claim, owner=0):
    """Publish a marked service directory under its proved private parent."""
    if os.path.basename(claim.root) != name:
        raise service_claims.Refused("the hosted-service content directory differs from the claim")
    for entry in removal_names(claim):
        try:
            os.stat(entry, dir_fd=parent, follow_symlinks=False)
        except FileNotFoundError:
            continue
        raise service_claims.Refused("the hosted-service directory is being removed")
    existing = proved(parent, name, claim, owner)
    if existing is False:
        raise service_claims.Refused("the hosted-service content directory has no matching owner mark")
    if existing is True:
        os.fsync(parent)
        return False
    stage = ".service-stage-" + secrets.token_hex(16)
    os.mkdir(stage, 0o700, dir_fd=parent)
    try:
        descriptor = os.open(stage, hosted_area.FLAGS, dir_fd=parent)
    except OSError:
        os.rmdir(stage, dir_fd=parent)
        raise
    staged = True
    try:
        mark = service_claims.root_mark(descriptor, claim)
        atomic_publish.publish_at(descriptor, service_claims.ROOT_MARK, mark, 0o600, ".service-mark-")
        os.fchmod(descriptor, claim.mode)
        os.fsync(descriptor)
        rename_exclusive(parent, stage, name)
        staged = False
        os.fsync(parent)
        return True
    finally:
        try:
            if staged:
                try:
                    os.unlink(service_claims.ROOT_MARK, dir_fd=descriptor)
                except FileNotFoundError:
                    pass
                os.rmdir(stage, dir_fd=parent)
        finally:
            os.close(descriptor)


def removal_names(claim):
    token = service_claims.ownership_label(claim).rsplit(".", 1)[-1]
    return ".service-removing-" + token, ".service-removal-" + token


def mount_id(directory):
    """Read Linux's mount identity for an open directory, including bind mounts."""
    with open("/proc/self/fdinfo/%d" % directory, encoding="ascii") as info:
        for line in info.read(4096).splitlines():
            if line.startswith("mnt_id:"):
                return int(line.split()[1])
    raise service_claims.Refused("the hosted-service directory has no readable mount identity")


def remove_entries(directory, mount, *, keep=""):
    """Remove entries through the held directory without traversing links or mounts."""
    with os.scandir(directory) as entries:
        for entry in entries:
            if entry.name == keep:
                continue
            if not entry.is_dir(follow_symlinks=False):
                os.unlink(entry.name, dir_fd=directory)
                continue
            child = os.open(entry.name, hosted_area.FLAGS, dir_fd=directory)
            try:
                if mount_id(child) != mount:
                    raise service_claims.Refused("the service content directory contains a mounted directory")
                remove_entries(child, mount)
                os.rmdir(entry.name, dir_fd=directory)
            finally:
                os.close(child)


def manifest_tree(paths):
    """Split a bounded manifest of relative file paths into its files and every directory above them."""
    if not isinstance(paths, list) or not 0 < len(paths) <= MANIFEST_FILES or len(set(paths)) != len(paths):
        raise service_claims.Refused("the manifest is empty, too long or repeats a file")
    directories = set()
    for path in paths:
        parts = path.split("/") if isinstance(path, str) else [""]
        if any(part in ("", ".", "..") or "\x00" in part for part in parts):
            raise service_claims.Refused("a manifest file does not lie beneath the directory in normal form")
        directories.update("/".join(parts[:end]) for end in range(1, len(parts)))
    if directories & set(paths) or len(directories) > MANIFEST_DIRECTORIES:
        raise service_claims.Refused("the manifest names a file as a directory or too many directories")
    return frozenset(paths), frozenset(directories)


def own_top_entry(name):
    return name in (service_claims.ROOT_MARK, MANIFEST_RECORD) or name.startswith(MANIFEST_STAGE)


def recorded_manifest(held, owner=0):
    """The manifest an earlier apply recorded in the root, or None when none was recorded."""
    try:
        data = private_files.read(MANIFEST_RECORD, MANIFEST_RECORD_LIMIT, owner, dir_fd=held)
    except FileNotFoundError:
        return None
    except private_files.Refused:
        raise service_claims.Refused("the directory's manifest record %s is not private; remove it and repeat" % MANIFEST_RECORD) from None
    try:
        return manifest_tree(json.loads(data.decode("utf-8")))
    except (ValueError, service_claims.Refused):
        raise service_claims.Refused("the directory's manifest record %s cannot be read; remove it and repeat" % MANIFEST_RECORD) from None


def record_manifest(held, manifest, owner=0):
    """Replace the root's manifest record atomically with the files of manifest."""
    data = json.dumps(sorted(manifest[0]), separators=(",", ":")).encode("utf-8")
    atomic_publish.publish_at(held, MANIFEST_RECORD, data, 0o600, MANIFEST_STAGE, owner=(owner, owner) if owner != os.geteuid() else None)
    os.fsync(held)


def union(manifest, other):
    """Every entry either manifest names; a path one names as a file and the other as a directory refuses."""
    if other is None:
        return manifest
    files, directories = manifest[0] | other[0], manifest[1] | other[1]
    if files & directories:
        raise ForeignEntry("two recorded manifests name one path as a file and as a directory")
    return files, directories


def prune(held, mount, earlier, manifest):
    """Remove, entry by entry, what the earlier manifest named and this one does not; a foreign entry refuses."""
    named = manifest[0] | manifest[1]
    for path in sorted(earlier[0] - named):
        remove_at(held, mount, path, False)
    for path in sorted(earlier[1] - named, key=lambda path: (-path.count("/"), path)):
        remove_at(held, mount, path, True)


def converge_manifest(held, mount, manifest, owner=0):
    """Record the union first, prune what an earlier apply named and this one drops, then record this manifest."""
    earlier = recorded_manifest(held, owner)
    if earlier == manifest:
        return False
    if earlier is not None:
        record_manifest(held, union(manifest, earlier), owner)
        prune(held, mount, earlier, manifest)
    record_manifest(held, manifest, owner)
    return True


def scan_manifest(directory, mount, manifest, prefix=""):
    """Refuse an entry the manifest does not name as exactly that kind, links and other mounts included."""
    files, directories = manifest
    with os.scandir(directory) as entries:
        for entry in entries:
            path = prefix + entry.name
            if (not prefix and own_top_entry(entry.name)) or (path in files and entry.is_file(follow_symlinks=False)):
                continue
            if path not in directories or not entry.is_dir(follow_symlinks=False):
                raise ForeignEntry("the directory holds an entry its manifest does not name")
            child = os.open(entry.name, hosted_area.FLAGS, dir_fd=directory)
            try:
                if mount_id(child) != mount:
                    raise ForeignEntry("the directory holds a mounted directory")
                scan_manifest(child, mount, manifest, path + "/")
            finally:
                os.close(child)


def remove_at(directory, mount, path, directory_entry):
    """Remove one manifest entry through held no-follow descriptors; an absent entry is already removed."""
    *parents, name = path.split("/")
    with ExitStack() as stack:
        held = directory
        for part in parents:
            try:
                held = os.open(part, hosted_area.FLAGS, dir_fd=held)
            except FileNotFoundError:
                return
            stack.callback(os.close, held)
            if mount_id(held) != mount:
                raise ForeignEntry("the directory holds a mounted directory")
        try:
            info = os.stat(name, dir_fd=held, follow_symlinks=False)
        except FileNotFoundError:
            return
        if not (stat.S_ISDIR if directory_entry else stat.S_ISREG)(info.st_mode):
            raise ForeignEntry("a manifest entry changed its kind")
        try:
            (os.rmdir if directory_entry else os.unlink)(name, dir_fd=held)
        except FileNotFoundError:
            return
        except OSError as failure:
            if failure.errno in (errno.ENOTEMPTY, errno.EEXIST):
                raise ForeignEntry("a manifest directory holds an entry the manifest does not name") from None
            raise
        os.fsync(held)


def remove_manifest(directory, mount, manifest):
    """Scan first, then unlink each manifest file and remove each emptied directory bottom-up, never recursively."""
    scan_manifest(directory, mount, manifest)
    files, directories = manifest
    for path in sorted(files):
        remove_at(directory, mount, path, False)
    for path in sorted(directories, key=lambda path: (-path.count("/"), path)):
        remove_at(directory, mount, path, True)


def retire(parent, name, claim, owner=0, manifest=None):
    """Remove the marked directory or resume its durably identified deletion, entry by entry when a manifest names them."""
    if os.path.basename(claim.root) != name:
        raise service_claims.Refused("the hosted-service content directory differs from the claim")
    stage, record = removal_names(claim)
    try:
        intent = private_files.read(record, 256, dir_fd=parent)
    except FileNotFoundError:
        intent = None
    if intent is not None:
        prefix = service_claims.ownership_label(claim).encode("ascii") + b"\n"
        if not intent.startswith(prefix) or re.fullmatch(rb"[0-9]+:[0-9]+\n", intent[len(prefix):]) is None:
            raise service_claims.Refused("the hosted-service directory has a malformed removal record")
    try:
        held = os.open(stage, hosted_area.FLAGS, dir_fd=parent)
    except FileNotFoundError:
        held = None
    if held is None:
        try:
            held = os.open(name, hosted_area.FLAGS, dir_fd=parent)
        except FileNotFoundError:
            if intent is None:
                return False
            os.unlink(record, dir_fd=parent)
            os.fsync(parent)
            return True
        try:
            mark = service_claims.root_mark(held, claim)
            info = os.fstat(held)
            if (info.st_uid != owner or stat.S_IMODE(info.st_mode) != claim.mode or not service_claims.owns_root(held, claim)
                    or intent is not None and intent != mark or mount_id(held) != mount_id(parent)):
                raise service_claims.Refused("the hosted-service directory cannot be proved for removal")
            if manifest is not None:
                manifest = union(manifest, recorded_manifest(held, owner))
                scan_manifest(held, mount_id(parent), manifest)
            if intent is None:
                atomic_publish.publish_at(parent, record, mark, 0o600, ".service-removal-stage-")
                intent = mark
            rename_exclusive(parent, stage=name, name=stage)
            os.fsync(parent)
        except BaseException:
            os.close(held)
            raise
    try:
        mount = mount_id(parent)
        info = os.fstat(held)
        if (intent != service_claims.root_mark(held, claim) or info.st_uid != owner
                or stat.S_IMODE(info.st_mode) != claim.mode or mount_id(held) != mount):
            raise service_claims.Refused("the staged service directory differs from the recorded removal")
        os.fsync(parent)
        if service_claims.owns_root(held, claim):
            if manifest is None:
                remove_entries(held, mount, keep=service_claims.ROOT_MARK)
            else:
                manifest = union(manifest, recorded_manifest(held, owner))
                remove_manifest(held, mount, manifest)
                for name in os.listdir(held):
                    if name != service_claims.ROOT_MARK and own_top_entry(name):
                        os.unlink(name, dir_fd=held)
            os.fsync(held)
            os.unlink(service_claims.ROOT_MARK, dir_fd=held)
            os.fsync(held)
        elif os.listdir(held):
            raise service_claims.Refused("the staged service directory has content without its owner mark")
        os.rmdir(stage, dir_fd=parent)
        os.fsync(parent)
        os.unlink(record, dir_fd=parent)
        os.fsync(parent)
        return True
    finally:
        os.close(held)
