"""Publish a hosted service directory with its ownership proof already in place."""

from __future__ import annotations

import ctypes
import errno
import os
import re
import secrets
import stat

from ansible_collections.bootwright.core.plugins.module_utils import atomic_publish, hosted_area, private_files, service_claims


RENAME_NOREPLACE = 1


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


def retire(parent, name, claim, owner=0):
    """Remove the marked directory or resume its durably identified deletion."""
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
            remove_entries(held, mount, keep=service_claims.ROOT_MARK)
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
