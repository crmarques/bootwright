"""Keep libvirt's disk paths attributable to the apply that created them."""

from __future__ import annotations

from contextlib import ExitStack, contextmanager
import errno
import os
import re
import secrets
import stat

from ansible_collections.bootwright.core.plugins.module_utils import (
    bounded_process, held_directory, host_lock, owned_service_directory, private_files,
)

IMAGES = "/var/lib/libvirt/images/bootwright"
LOCK = "libvirt-machine-disks.lock"
MARK = "user.bootwright.libvirt-owner"
RESET_MARK = "user.bootwright.libvirt-root-reset"
NAME = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")
OWNER = re.compile(r"ctx-[0-9a-f]{32}")
CREATOR = re.compile(r"op-[0-9a-f]{32}")
UUID = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}")


class Refused(ValueError):
    """The frozen disk paths or their ownership could not be proved."""


def claim(request, creator, images):
    identity = request["identity"]
    context, machine, owner = (identity[key] for key in ("context", "object", "ownershipId"))
    uuid = request["uuid"]
    exact = ((NAME, context), (NAME, machine), (OWNER, owner), (CREATOR, creator), (UUID, uuid))
    if not all(rule.fullmatch(value) for rule, value in exact):
        raise Refused("the disk request has no exact owner and Machine")
    directory = os.path.join(images, context, "machines", machine)
    disks = request["disks"]
    if request["directory"] != directory or not 1 <= len(disks) <= 8 or disks[0]["name"] != "root":
        raise Refused("the disk request has no exact Machine directory and root disk")
    sizes = {}
    for disk in disks:
        name, size = disk["name"], disk["sizeGiB"]
        if not NAME.fullmatch(name) or (not isinstance(size, int) or isinstance(size, bool)) or size < 1:
            raise Refused("the disk request names an invalid disk")
        image = name + ".qcow2"
        if disk["path"] != os.path.join(directory, image) or image in sizes:
            raise Refused("the disk request names an invalid image path")
        sizes[image] = size
    return directory, sizes, "\n".join((owner, creator, context, machine, uuid)).encode("ascii")


def owner_mark(descriptor, owner, name):
    info = os.fstat(descriptor)
    return owner + ("\n%s\n%d:%d\n" % (name, info.st_dev, info.st_ino)).encode("ascii")


def read_owner_mark(descriptor):
    try:
        return os.getxattr(descriptor, MARK)
    except OSError as error:
        if error.errno != errno.ENODATA:
            raise
        return None


def marked(descriptor, owner, name):
    return read_owner_mark(descriptor) == owner_mark(descriptor, owner, name)


@contextmanager
def image_at(directory, name):
    """Open one regular single-link image under a held, root-owned directory."""
    try:
        entry = os.stat(name, dir_fd=directory, follow_symlinks=False)
    except FileNotFoundError:
        yield None
        return
    if not stat.S_ISREG(entry.st_mode) or entry.st_nlink != 1:
        raise Refused("a disk path names an unsafe entry")
    image = os.open(name, private_files.OPEN_READ, dir_fd=directory)
    try:
        if held_directory.identity(entry) != held_directory.identity(os.fstat(image)):
            raise Refused("the disk changed during its proof")
        if owned_service_directory.mount_id(image) != owned_service_directory.mount_id(directory):
            raise Refused("a disk is provided by a mounted file")
        yield image
    finally:
        os.close(image)


def stage_of(name):
    return ".creating-" + name


def prove_images(directory, sizes, owner):
    held = set()
    allowed = set(sizes) | {stage_of(name) for name in sizes}
    with os.scandir(directory) as entries:
        if any(entry.name not in allowed for entry in entries):
            raise Refused("the Machine disk directory contains an unregistered entry")
    for name in sizes:
        with image_at(directory, name) as image:
            if image is not None:
                if not marked(image, owner, name):
                    raise Refused("a present disk does not carry this apply's owner mark")
                held.add(name)
        with image_at(directory, stage_of(name)) as image:
            if image is not None:
                check_stage(image, owner, name)
    return held


def check_stage(descriptor, owner, name):
    info = os.fstat(descriptor)
    if info.st_uid != os.geteuid() or not marked(descriptor, owner, name):
        raise Refused("a staged disk does not belong to this apply")


@contextmanager
def directory_stage(parent, name, owner, *, create=False, mode=0o711):
    """Hold the private directory publication stage and prove that it is ours."""
    stage = stage_of(name)
    if create and not held_directory.exists(parent, stage):
        create_directory_stage(parent, name, owner)
    try:
        descriptor = os.open(stage, held_directory.DIRECTORY, dir_fd=parent)
    except FileNotFoundError:
        yield None
        return
    try:
        info = os.fstat(descriptor)
        mark, expected = read_owner_mark(descriptor), owner_mark(descriptor, owner, name)
        with os.scandir(descriptor) as entries:
            empty = next(entries, None) is None
        if (not empty or info.st_uid != os.geteuid() or stat.S_IMODE(info.st_mode) not in (0o700, mode)
                or owned_service_directory.mount_id(descriptor) != owned_service_directory.mount_id(parent)):
            raise Refused("the prepared Machine disk directory is unsafe")
        if mark != expected:
            raise Refused("the prepared Machine disk directory has another owner")
        yield descriptor
    finally:
        os.close(descriptor)


def create_directory_stage(parent, name, owner):
    """Bind a new directory to this apply before giving it a reusable name."""
    temporary = ".libvirt-stage-" + secrets.token_hex(16)
    os.mkdir(temporary, 0o700, dir_fd=parent)
    pending = True
    try:
        descriptor = os.open(temporary, held_directory.DIRECTORY, dir_fd=parent)
        try:
            os.setxattr(descriptor, MARK, owner_mark(descriptor, owner, name))
            os.fsync(descriptor)
            owned_service_directory.rename_exclusive(parent, temporary, stage_of(name))
            pending = False
            os.fsync(parent)
        finally:
            os.close(descriptor)
    finally:
        if pending:
            os.rmdir(temporary, dir_fd=parent)


def publish_directory(parent, name, owner, mode):
    """Install its fully marked leaf, leaving every pre-existing leaf untouched."""
    with directory_stage(parent, name, owner, create=True, mode=mode) as stage:
        os.fchmod(stage, mode)
        os.fsync(stage)
        owned_service_directory.rename_exclusive(parent, stage_of(name), name)
        os.fsync(parent)


@contextmanager
def disk_directory(path, owner, *, create=False, mode=0o711):
    parent_path, name = os.path.split(path)
    with held_directory.hold(parent_path, (0, os.geteuid()), absent=True, absent_parents=True,
                             prove=True, create=0o711 if create else None) as parent:
        if parent is None:
            yield None, None, name
            return
        if create and not held_directory.exists(parent, name):
            publish_directory(parent, name, owner, mode)
        try:
            descriptor = os.open(name, held_directory.DIRECTORY, dir_fd=parent)
        except FileNotFoundError:
            yield parent, None, name
            return
        try:
            info = os.fstat(descriptor)
            if (info.st_uid != os.geteuid() or stat.S_IMODE(info.st_mode) != mode or not marked(descriptor, owner, name)
                    or owned_service_directory.mount_id(descriptor) != owned_service_directory.mount_id(parent)):
                raise Refused("the Machine disk directory does not carry this apply's owner mark")
            yield parent, descriptor, name
        finally:
            os.close(descriptor)


def standalone_image(path, owner, creator, context, machine, uuid, *, images=IMAGES):
    """Recognize a marked native image and prove it cannot resolve another file."""
    exact = ((OWNER, owner), (CREATOR, creator), (NAME, context), (NAME, machine), (UUID, uuid))
    if not all(isinstance(value, str) and rule.fullmatch(value) for rule, value in exact):
        return False
    directory, name = os.path.split(path)
    if directory != os.path.join(images, context, "machines", machine):
        return False
    if not name.endswith(".qcow2") or not NAME.fullmatch(name[:-6]):
        return False
    mark = "\n".join((owner, creator, context, machine, uuid)).encode("ascii")
    try:
        with disk_directory(directory, mark) as (_parent, held, _leaf):
            if held is None:
                return False
            with image_at(held, name) as image:
                if image is None or not marked(image, mark, name):
                    return False
                header = os.pread(image, 104, 0)
                # QCOW2 v3 fixes both the backing-file location and the
                # incompatible-feature word in its initial header. Bit 2
                # denotes a separate external (raw) data file.
                return (len(header) == 104 and header[:8] == b"QFI\xfb\x00\x00\x00\x03"
                        and not any(header[8:20]) and not int.from_bytes(header[72:80], "big") & (1 << 2))
    except (OSError, Refused):
        return False


@contextmanager
def hold_image(directory, lock, name):
    """Take QEMU's own file lock without modifying QCOW2 metadata."""
    path = "/proc/self/fd/%d/%s" % (directory, name)
    disk_options = "driver=raw,file.driver=file,file.filename=" + path + ",file.locking=on"
    fence = ExitStack()
    try:
        try:
            alive = fence.enter_context(bounded_process.hold_prompt(
                ["/usr/bin/qemu-io", "--image-opts", disk_options], b"qemu-io> ",
                timeout=5, environment={"LC_ALL": "C", "PATH": "/usr/bin:/usr/sbin"}, pass_fds=(directory, lock)))
            yield alive
        finally:
            fence.close()
    except bounded_process.Failure:
        raise Refused("QEMU could not hold exclusive access to a Machine disk") from None


def make_image(image, lock, size):
    path = "/proc/self/fd/%d" % image
    arguments = ["/usr/bin/qemu-img", "create", "-f", "qcow2", path, "%dG" % size]
    try:
        result = bounded_process.run(arguments, timeout=300, limit=4096, environment={"LC_ALL": "C", "PATH": "/usr/bin:/usr/sbin"},
                                     pass_fds=(image, lock))
    except bounded_process.Failure:
        raise Refused("qemu-img could not create the disk at its frozen size") from None
    if result.code != 0:
        raise Refused("qemu-img could not create the disk at its frozen size")


def stage_image(directory, lock, name, size, owner, reset_mark, create_image):
    stage = stage_of(name)
    if not held_directory.exists(directory, stage):
        descriptor = os.open(".", os.O_TMPFILE | os.O_RDWR | os.O_CLOEXEC, 0o600, dir_fd=directory)
        try:
            os.fchmod(descriptor, 0o600)
            os.setxattr(descriptor, MARK, owner_mark(descriptor, owner, name))
            create_image(descriptor, lock, size)
            if reset_mark:
                os.setxattr(descriptor, RESET_MARK, reset_mark.encode("ascii"))
            os.fsync(descriptor)
            os.link("/proc/self/fd/" + str(descriptor), stage, dst_dir_fd=directory, follow_symlinks=True)
            os.fsync(directory)
        finally:
            os.close(descriptor)
    with image_at(directory, stage) as image:
        check_stage(image, owner, name)
        try:
            witness = os.getxattr(image, RESET_MARK)
        except OSError as error:
            if error.errno != errno.ENODATA:
                raise
            witness = b""
        if witness != reset_mark.encode("ascii"):
            raise Refused("the prepared image belongs to another disk action")
    return stage


def publish_image(directory, lock, name, size, owner, *, verify_replacement=None, verify_staging=None, reset_mark="",
                  create_image=make_image, hold=hold_image):
    reused_stage = held_directory.exists(directory, stage_of(name))
    stage = stage_image(directory, lock, name, size, owner, reset_mark, create_image)
    with ExitStack() as stack:
        locked = [stack.enter_context(hold(directory, lock, stage))]
        if verify_replacement is not None:
            if held_directory.exists(directory, name):
                locked.append(stack.enter_context(hold(directory, lock, name)))
            verify_replacement()
        elif reused_stage and (verify_staging is None or not verify_staging()):
            raise Refused("the hypervisor did not prove the prepared image unused")
        for alive in locked:
            alive()
        if verify_replacement is None:
            owned_service_directory.rename_exclusive(directory, stage, name)
        else:
            os.replace(stage, name, src_dir_fd=directory, dst_dir_fd=directory)
        os.fsync(directory)


def retire_images(parent, directory, machine, existing, sizes, lock, verify, hold):
    stages = {stage_of(disk) for disk in sizes if held_directory.exists(directory, stage_of(disk))}
    with ExitStack() as stack:
        locked = [stack.enter_context(hold(directory, lock, image)) for image in sorted(existing | stages)]
        if verify is not None and not verify():
            raise Refused("the hypervisor did not prove every Machine image unused")
        for alive in locked:
            alive()
        for image in sorted(existing | stages):
            try:
                os.unlink(image, dir_fd=directory)
            except FileNotFoundError:
                pass
        os.fsync(directory)
        os.rmdir(machine, dir_fd=parent)
        os.fsync(parent)


def run(request, creator, state, *, images=IMAGES, lock_root=host_lock.ROOT, create_image=make_image,
        verify_retirement=None, verify_staging=None, hold=hold_image):
    if state not in ("proved", "present", "absent"):
        raise Refused("unsupported Machine disk state")
    path, sizes, owner = claim(request, creator, images)
    if state == "proved":
        with disk_directory(path, owner) as (parent, directory, name):
            pending = False
            if parent is not None:
                with directory_stage(parent, name, owner) as stage:
                    pending = stage is not None
            return {"changed": False, "held": pending or directory is not None,
                    "disks": sorted(prove_images(directory, sizes, owner)) if directory is not None else []}
    lock = host_lock.hold(LOCK, creator, root=lock_root)
    try:
        with disk_directory(path, owner, create=state == "present") as (parent, directory, name):
            if directory is None:
                if parent is None:
                    return {"changed": False}
                with directory_stage(parent, name, owner) as stage:
                    if stage is None:
                        return {"changed": False}
                    os.rmdir(stage_of(name), dir_fd=parent)
                    os.fsync(parent)
                    return {"changed": True}
            with directory_stage(parent, name, owner) as stage:
                if stage is not None:
                    raise Refused("the Machine has both a published and a prepared disk directory")
            existing = prove_images(directory, sizes, owner)
            if state == "present":
                for image, size in sizes.items():
                    if image not in existing:
                        publish_image(directory, lock, image, size, owner, verify_staging=verify_staging, create_image=create_image, hold=hold)
                return {"changed": len(existing) != len(sizes)}
            retire_images(parent, directory, name, existing, sizes, lock, verify_retirement, hold)
            return {"changed": True}
    finally:
        host_lock.release(lock)
