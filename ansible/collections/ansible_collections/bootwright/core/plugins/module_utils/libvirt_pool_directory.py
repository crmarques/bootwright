"""Prove the native media directory before using a libvirt pool."""

from __future__ import annotations

import os

from ansible_collections.bootwright.core.plugins.module_utils import host_lock, libvirt_disks


MODE = 0o755


def claim(request, creator, images):
    identity = request["identity"]
    context, provider, owner = (identity[key] for key in ("context", "object", "ownershipId"))
    uuid = request["poolUUID"]
    expected = ((libvirt_disks.NAME, context), (libvirt_disks.NAME, provider), (libvirt_disks.OWNER, owner),
                (libvirt_disks.CREATOR, creator), (libvirt_disks.UUID, uuid))
    if not all(rule.fullmatch(value) for rule, value in expected):
        raise libvirt_disks.Refused("the pool request has no exact owner and provider")
    directory = os.path.join(images, context, "providers", provider, "vmedia")
    if directory != request["poolPath"] or request["poolName"] != "bootwright-%s-%s-vmedia" % (context, provider):
        raise libvirt_disks.Refused("the pool request has no exact provider media directory")
    return directory, "\n".join((owner, creator, context, provider, uuid)).encode("ascii")


def contents(directory):
    if directory is None:
        return False
    with os.scandir(directory) as entries:
        return next(entries, None) is not None


def read(path, owner, state):
    with libvirt_disks.disk_directory(path, owner, mode=MODE) as (parent, directory, name):
        pending = False
        if parent is not None:
            with libvirt_disks.directory_stage(parent, name, owner, mode=MODE) as stage:
                pending = stage is not None
        if state == "empty" and contents(directory):
            raise libvirt_disks.Refused("the owned media directory still holds files or volumes")
        return {"changed": False, "held": pending or directory is not None, "published": directory is not None}


def run(request, creator, state, *, images=libvirt_disks.IMAGES, lock_root=host_lock.ROOT):
    if state not in ("proved", "empty", "present", "absent"):
        raise libvirt_disks.Refused("unsupported provider pool state")
    path, owner = claim(request, creator, images)
    if state in ("proved", "empty"):
        return read(path, owner, state)
    with host_lock.exclusive(libvirt_disks.LOCK, creator, wait=host_lock.GRACE, root=lock_root):
        before = read(path, owner, "proved")
        with libvirt_disks.disk_directory(path, owner, create=state == "present", mode=MODE) as (parent, directory, name):
            if state == "present":
                return {"changed": not before["published"]}
            if contents(directory):
                raise libvirt_disks.Refused("the owned media directory still holds files or volumes")
            changed = False
            if directory is not None:
                os.rmdir(name, dir_fd=parent)
                changed = True
            if parent is not None:
                with libvirt_disks.directory_stage(parent, name, owner, mode=MODE) as stage:
                    if stage is not None:
                        os.rmdir(libvirt_disks.stage_of(name), dir_fd=parent)
                        changed = True
                os.fsync(parent)
            return {"changed": changed}
