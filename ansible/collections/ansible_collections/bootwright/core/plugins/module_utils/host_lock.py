"""The one host lock helper: exclusion of one host-global transaction and proof that a run lives.

A host lock is a root-only file under ROOT, taken with flock. The lock belongs
to the open file description, so it is held while any descriptor of that
description is open in any process, including a child that inherited it, and it
ends when the last one closes, whether the holder exited or was killed. No
function here reads a file's time or age: a lock is free only when no process
holds it, and nothing deletes a lock file except retire, which does so only
while holding it. Callers pass a name, never a path, and map Busy and Unsafe to
their own refusals; this module chooses none.

exclusive refuses busy, naming the holder, once its bound passes. hold takes a
lock for the life of a run and returns its descriptor, which the caller passes
to release; inherit lets children started by exec keep it, and
bounded_process.run reaches a child with pass_fds. A child made by fork without
exec holds the lock like one that inherited it, so a holder that forks closes
the descriptor in the child. probe answers whether a lock is absent, free or
held; a probe takes the lock for an instant and releases it, so exclusive with
no wait may see one busy answer while a probe runs, and hold retries for GRACE
seconds before it refuses. A holder label is at most 256 printable ASCII bytes
written into the file by the holder. It is advisory: release clears it, but a
killed holder leaves it, and a new holder writes it just after it takes the
lock, so a Busy may name a holder that has gone, or none. An empty label is
unknown. Any OSError other than the refusals named here (permission denied, a
read-only file system, no space) propagates for the caller to map.

A root is ROOT itself or one area directly under it, such as the remote run
leases' area; an area opens through ROOT, so a symlinked or foreign ROOT refuses
for the area too. retire_held unlinks a lock its caller holds, listed names the
locks an area holds, and remove_area removes an area only while it is empty.

This file imports only the standard library and no sibling, so a worker shipped
as one source can carry it unchanged. It stays within the managed-host Python
floor.
"""

from __future__ import annotations

import contextlib
import errno
import fcntl
import os
import re
import stat
import time

ROOT = "/run/bootwright"
NAME = re.compile(r"[a-z0-9][a-z0-9.-]{0,62}\.lock")
AREA = re.compile(r"[a-z0-9][a-z0-9-]{0,62}")
HOLDER_BOUND = 256
RETRY = 0.05
LOST_RACES = 16
GRACE = 0.25
DIRECTORY = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC
CREATE = os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC
EXISTING = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC
LINK_REFUSALS = (errno.ELOOP, errno.ENOTDIR)


class Busy(Exception):
    """The lock is held; holder is the label its holder wrote, or empty when none is readable."""

    def __init__(self, name, holder=""):
        super().__init__("host lock %s is held%s" % (name, " by " + holder if holder else ""))
        self.name = name
        self.holder = holder


class Unsafe(Exception):
    """The root or the lock file is not a root-only regular entry of the effective user; reason is closed."""

    def __init__(self, reason):
        super().__init__(reason)
        self.reason = reason


def check_name(name):
    if not isinstance(name, str) or NAME.fullmatch(name) is None:
        raise ValueError("a host lock is named by a short lowercase name ending in .lock, never a path")


def label_of(holder):
    if not isinstance(holder, str) or not holder.isascii() or not holder.isprintable() or len(holder) > HOLDER_BOUND:
        raise ValueError("a holder label is at most %d printable ASCII characters" % HOLDER_BOUND)
    return holder.encode("ascii")


def owned_private(info, kind):
    return kind(info.st_mode) and info.st_uid == os.geteuid() and info.st_mode & 0o077 == 0


def open_directory(path, create, parent=None):
    if create:
        try:
            os.mkdir(path, 0o700, dir_fd=parent)
        except FileExistsError:
            pass
    try:
        descriptor = os.open(path, DIRECTORY, dir_fd=parent)
    except OSError as error:
        if error.errno in LINK_REFUSALS:
            raise Unsafe("root-unsafe") from None
        raise
    try:
        if not owned_private(os.fstat(descriptor), stat.S_ISDIR):
            raise Unsafe("root-unsafe")
    except BaseException:
        os.close(descriptor)
        raise
    return descriptor


def area_of(root):
    """The area name when root is one directory directly under ROOT, else None."""
    parent, area = os.path.split(root)
    return area if parent == ROOT and AREA.fullmatch(area) is not None else None


def open_root(root, create):
    area = area_of(root)
    if area is None:
        return open_directory(root, create)
    parent = open_directory(ROOT, create)
    try:
        return open_directory(area, create, parent)
    finally:
        os.close(parent)


def open_lock(root_fd, name, flags):
    try:
        descriptor = os.open(name, flags, 0o600, dir_fd=root_fd)
    except OSError as error:
        if error.errno in LINK_REFUSALS:
            raise Unsafe("lock-unsafe") from None
        raise
    try:
        info = os.fstat(descriptor)
        if not owned_private(info, stat.S_ISREG) or info.st_nlink != 1:
            raise Unsafe("lock-unsafe")
    except BaseException:
        os.close(descriptor)
        raise
    return descriptor


def names_inode(root_fd, name, descriptor):
    """Whether the entry now named name is the file the descriptor holds."""
    try:
        current = os.stat(name, dir_fd=root_fd, follow_symlinks=False)
    except FileNotFoundError:
        return False
    held = os.fstat(descriptor)
    return (current.st_dev, current.st_ino) == (held.st_dev, held.st_ino)


def holder_of(descriptor):
    """The label the holder wrote, or empty when it is unreadable, too long or not printable ASCII."""
    try:
        data = os.pread(descriptor, HOLDER_BOUND + 1, 0)
        text = data.decode("ascii")
    except (OSError, UnicodeDecodeError):
        return ""
    return text if len(data) <= HOLDER_BOUND and text.isprintable() else ""


def try_once(root_fd, name):
    """The descriptor holding the lock, or None when the entry changed between open and lock; raises Busy when held."""
    descriptor = open_lock(root_fd, name, CREATE)
    try:
        try:
            fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise Busy(name, holder_of(descriptor)) from None
        if names_inode(root_fd, name, descriptor):
            return descriptor
    except BaseException:
        os.close(descriptor)
        raise
    os.close(descriptor)
    return None


def take(name, holder, wait, inherit, root):
    check_name(name)
    label = label_of(holder)
    root_fd = open_root(root, True)
    try:
        deadline = time.monotonic() + wait
        lost = 0
        while True:
            try:
                descriptor = try_once(root_fd, name)
            except FileNotFoundError:
                lost += 1
                if lost >= LOST_RACES:
                    raise
                os.close(root_fd)
                root_fd = None
                root_fd = open_root(root, True)
                continue
            except Busy:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise
                time.sleep(min(RETRY, remaining))
                continue
            if descriptor is not None:
                break
            lost += 1
            if lost >= LOST_RACES:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise Busy(name)
                time.sleep(min(RETRY, remaining))
    finally:
        if root_fd is not None:
            os.close(root_fd)
    try:
        os.ftruncate(descriptor, 0)
        os.pwrite(descriptor, label, 0)
        os.set_inheritable(descriptor, inherit)
    except BaseException:
        os.close(descriptor)
        raise
    return descriptor


@contextlib.contextmanager
def exclusive(name, holder, wait=0.0, root=ROOT):
    """Hold the named lock for the block, waiting up to wait seconds, then raise Busy naming its holder."""
    descriptor = take(name, holder, wait, False, root)
    try:
        yield descriptor
    finally:
        release(descriptor)


def take_shared(name, root, create):
    check_name(name)
    try:
        root_fd = open_root(root, create)
    except FileNotFoundError:
        if create:
            raise
        return None
    try:
        for unused in range(LOST_RACES):
            try:
                descriptor = open_lock(root_fd, name, CREATE if create else EXISTING)
            except FileNotFoundError:
                if create:
                    raise
                return None
            try:
                fcntl.flock(descriptor, fcntl.LOCK_SH | fcntl.LOCK_NB)
                if names_inode(root_fd, name, descriptor):
                    return descriptor
            except BlockingIOError:
                holder = holder_of(descriptor)
                os.close(descriptor)
                raise Busy(name, holder) from None
            except BaseException:
                os.close(descriptor)
                raise
            os.close(descriptor)
        raise Busy(name)
    finally:
        os.close(root_fd)


@contextlib.contextmanager
def shared(name, root=ROOT, *, create=False):
    """Hold the current named inode for a read, yielding None for confirmed absence."""
    descriptor = take_shared(name, root, create)
    try:
        yield descriptor
    finally:
        if descriptor is not None:
            os.close(descriptor)


def hold(name, holder, inherit=False, root=ROOT):
    """Take the lock, retrying for GRACE seconds, or raise Busy; the returned descriptor holds it until it and its copies are closed."""
    return take(name, holder, GRACE, inherit, root)


def release(descriptor):
    """Clear the holder label and close the descriptor; a copy a child holds keeps the lock, with no label."""
    try:
        with contextlib.suppress(OSError):
            os.ftruncate(descriptor, 0)
    finally:
        os.close(descriptor)


def probe(name, root=ROOT):
    """absent, free or held, creating nothing and reading no time."""
    check_name(name)
    try:
        root_fd = open_root(root, False)
    except FileNotFoundError:
        return "absent"
    try:
        try:
            descriptor = open_lock(root_fd, name, EXISTING)
        except FileNotFoundError:
            return "absent"
        try:
            try:
                fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                return "held"
            return "free" if names_inode(root_fd, name, descriptor) else "absent"
        finally:
            os.close(descriptor)
    finally:
        os.close(root_fd)


def retire(name, root=ROOT):
    """Remove the named lock file while holding it; raise Busy when held. Answers whether a file was removed."""
    check_name(name)
    try:
        root_fd = open_root(root, False)
    except FileNotFoundError:
        return False
    try:
        try:
            descriptor = open_lock(root_fd, name, EXISTING)
        except FileNotFoundError:
            return False
        try:
            try:
                fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                raise Busy(name, holder_of(descriptor)) from None
            if not names_inode(root_fd, name, descriptor):
                return False
            os.unlink(name, dir_fd=root_fd)
            return True
        finally:
            os.close(descriptor)
    finally:
        os.close(root_fd)


def retire_held(descriptor, name, root=ROOT):
    """Unlink the named lock that descriptor, the caller's own hold, holds, then release it. Answers whether a file was removed."""
    check_name(name)
    try:
        try:
            root_fd = open_root(root, False)
        except FileNotFoundError:
            return False
        try:
            if not names_inode(root_fd, name, descriptor):
                return False
            os.unlink(name, dir_fd=root_fd)
            return True
        finally:
            os.close(root_fd)
    finally:
        release(descriptor)


def listed(root=ROOT):
    """The lock names the root holds, sorted; any other entry is left unnamed."""
    try:
        root_fd = open_root(root, False)
    except FileNotFoundError:
        return []
    try:
        return sorted(name for name in os.listdir(root_fd) if NAME.fullmatch(name) is not None)
    finally:
        os.close(root_fd)


def remove_area(root):
    """Remove an area under ROOT that names nothing; answers False, removing nothing, while it holds any entry or is gone."""
    area = area_of(root)
    if area is None:
        raise ValueError("only an area under the host lock root is removed")
    try:
        parent = open_directory(ROOT, False)
    except FileNotFoundError:
        return False
    try:
        try:
            os.close(open_directory(area, False, parent))
            os.rmdir(area, dir_fd=parent)
        except FileNotFoundError:
            return False
        except OSError as error:
            if error.errno in (errno.ENOTEMPTY, errno.EEXIST):
                return False
            raise
        return True
    finally:
        os.close(parent)
