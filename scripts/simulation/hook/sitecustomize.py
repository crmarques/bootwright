"""What Python on a simulated host does differently, because its disks are files and its file systems are folders."""

import fcntl
import os
import types

_fstat, _ioctl = os.fstat, fcntl.ioctl


def fstat(file):
    """A disk has the number that the kernel shows for its name."""
    try:
        name = os.readlink("/proc/self/fd/%d" % file).partition("/dev/")[2]
        with open("/sys/class/block/%s/dev" % name) as stream:
            return types.SimpleNamespace(st_rdev=os.makedev(*map(int, stream.read().split(":"))))
    except (OSError, TypeError, ValueError):
        return _fstat(file)


def ioctl(file, request, *more):
    """FIFREEZE and FITHAW: a file system in memory cannot freeze. It has nothing to write either."""
    return 0 if request in (0xC0045877, 0xC0045878) else _ioctl(file, request, *more)


os.fstat, fcntl.ioctl = fstat, ioctl
