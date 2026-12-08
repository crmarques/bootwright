"""An opened file's durable identity without persisting its current device number."""

from __future__ import annotations

import ctypes
import fcntl
import os
import re
import struct

# Linux fs.h defines FS_IOC_GETVERSION as _IOR('v', 1, long).
GET_GENERATION = (2 << 30) | (struct.calcsize("@l") << 16) | (ord("v") << 8) | 1
# linux/stat.h's fixed statx ABI places stx_btime at 0x50 in a 256-byte result.
AT_EMPTY_PATH = 0x1000
STATX_BTIME = 0x0800
BIRTH = re.compile(r"b(-?(?:0|[1-9][0-9]{0,18}))\.([0-9]{9})\Z")
GENERATION = re.compile(r"g(0|[1-9][0-9]{0,9})\Z")


class Refused(ValueError):
    """The filesystem did not prove a durable identity on the held parent device."""


def generation(descriptor):
    # The ioctl number carries sizeof(long), but the filesystem returns its
    # 32-bit inode generation in the first native-endian integer.
    value = bytearray(struct.calcsize("@l"))
    try:
        fcntl.ioctl(descriptor, GET_GENERATION, value, True)
    except OSError:
        return None
    return "g%d" % struct.unpack_from("=I", value)[0]


def birth(descriptor):
    statx = getattr(ctypes.CDLL(None, use_errno=True), "statx", None)
    if statx is None:
        return None
    statx.argtypes = (ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_uint, ctypes.c_void_p)
    statx.restype = ctypes.c_int
    result = ctypes.create_string_buffer(256)
    if statx(descriptor, b"", AT_EMPTY_PATH, STATX_BTIME, result) != 0 or not struct.unpack_from("=I", result)[0] & STATX_BTIME:
        return None
    seconds, nanos = struct.unpack_from("=qI", result, 0x50)
    return "b%d.%09d" % (seconds, nanos) if nanos < 1_000_000_000 else None


def valid(value):
    if not isinstance(value, dict) or set(value) != {"inode", "birth"}:
        return False
    inode, token = value["inode"], value["birth"]
    if isinstance(inode, bool) or not isinstance(inode, int) or not 0 < inode < (1 << 64) or not isinstance(token, str):
        return False
    stamp = BIRTH.fullmatch(token)
    if stamp is not None:
        return stamp[1] != "-0" and -(1 << 63) <= int(stamp[1]) < (1 << 63)
    count = GENERATION.fullmatch(token)
    return count is not None and int(count[1]) < (1 << 32)


def snapshot(descriptor, parent, source=None):
    """Read the identity using the selected native source, or choose one for new custody."""
    info = os.fstat(descriptor)
    if info.st_dev != os.fstat(parent).st_dev or source not in (None, "g", "b"):
        raise Refused("file identity")
    if source is None:
        proof = generation(descriptor) or birth(descriptor)
    elif source == "g":
        proof = generation(descriptor)
    else:
        proof = birth(descriptor)
    identity = {"inode": info.st_ino, "birth": proof}
    if not valid(identity):
        raise Refused("file identity")
    return identity


def read(descriptor, parent, expected=None):
    """Verify the open inode using the same source that created its record."""
    if expected is not None and not valid(expected):
        raise Refused("file identity")
    identity = snapshot(descriptor, parent, None if expected is None else expected["birth"][0])
    if expected is not None and identity != expected:
        raise Refused("file identity")
    return identity
