"""Stage lent files and keep them while their writer or a child holds the lease."""

from __future__ import annotations

import contextlib
import os
import re
import secrets
import shutil

from ansible_collections.bootwright.core.plugins.module_utils import host_lock

ROOT = host_lock.ROOT
POOL_LOCK = "lent-custody.lock"
LEND_LOCK = "lend.lock"
DIRECTORY = re.compile(r"lend-(?:stage-)?[0-9a-f]{32}")


def _sweep(root):
    """Remove an attributable directory only while holding its lease and the pool lock."""
    changed = False
    with os.scandir(root) as entries:
        for entry in entries:
            if not DIRECTORY.fullmatch(entry.name) or not entry.is_dir(follow_symlinks=False):
                continue
            try:
                descriptor = host_lock.take(LEND_LOCK, "custody cleanup", 0.0, False, entry.path)
            except (host_lock.Busy, host_lock.Unsafe, FileNotFoundError):
                continue
            try:
                shutil.rmtree(entry.path)
                changed = True
            finally:
                os.close(descriptor)
    return changed


def collect(root=None):
    """Collect unheld lent files during an inverse or after releasing a lend."""
    root = ROOT if root is None else root
    with host_lock.exclusive(POOL_LOCK, "collecting lent files", host_lock.GRACE, root):
        return _sweep(root)


@contextlib.contextmanager
def lend(stage, root=None):
    """Publish one private directory and yield its final path and inheritable descriptor."""
    root = ROOT if root is None else root
    identity = secrets.token_hex(16)
    pending = os.path.join(root, "lend-stage-" + identity)
    final = os.path.join(root, "lend-" + identity)
    descriptor = None
    try:
        with host_lock.exclusive(POOL_LOCK, "lending files", host_lock.GRACE, root):
            _sweep(root)
            if os.path.lexists(final):
                raise FileExistsError("the lent file directory already exists")
            os.mkdir(pending, 0o700)
            try:
                descriptor = host_lock.hold(LEND_LOCK, identity, inherit=True, root=pending)
                stage(pending)
                os.rename(pending, final)
            except BaseException:
                shutil.rmtree(pending, ignore_errors=True)
                raise
        yield final, descriptor
    finally:
        if descriptor is not None:
            # A child may still hold the file description after the caller
            # stops. Reacquire before removal instead of unlocking that child.
            os.close(descriptor)
            with contextlib.suppress(host_lock.Busy):
                collect(root)
