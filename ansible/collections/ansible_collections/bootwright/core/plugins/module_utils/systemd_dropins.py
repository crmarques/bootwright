"""Ownership proof for trusted systemd type-wide vendor drop-ins."""

from __future__ import annotations

import os
import shlex
import stat


def vendor_dropins(value, root="/", owner=0):
    """Accept only trusted vendor type-wide service defaults, never overrides.

    systemctl renders its string array with shell_maybe_quote, separated by
    spaces (systemd src/shared/bus-print-properties.c). Parse that data without
    shell evaluation, then prove each direct vendor file through held directory
    descriptors. The optional root/owner are the filesystem test boundary.
    """
    if not isinstance(value, str) or len(value) > 16384:
        return False
    try:
        paths = shlex.split(value)
    except ValueError:
        return False
    if not paths:
        return value == ""
    prefix = "/usr/lib/systemd/system/service.d/"
    if len(paths) > 64 or any(
        not path.startswith(prefix) or not path.endswith(".conf")
        or "/" in path[len(prefix):] or not path[len(prefix):]
        or any(ord(character) < 32 or ord(character) == 127 for character in path)
        for path in paths
    ):
        return False
    directory = None
    try:
        flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC
        directory = os.open(root, flags)
        for component in (None, "usr", "lib", "systemd", "system", "service.d"):
            if component is not None:
                child = os.open(component, flags, dir_fd=directory)
                os.close(directory)
                directory = child
            info = os.fstat(directory)
            if info.st_uid != owner or stat.S_IMODE(info.st_mode) & 0o022:
                return False
        for path in paths:
            descriptor = os.open(path[len(prefix):], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC, dir_fd=directory)
            try:
                info = os.fstat(descriptor)
                if not stat.S_ISREG(info.st_mode) or info.st_uid != owner or stat.S_IMODE(info.st_mode) & 0o022:
                    return False
            finally:
                os.close(descriptor)
        return True
    except OSError:
        return False
    finally:
        if directory is not None:
            os.close(directory)
