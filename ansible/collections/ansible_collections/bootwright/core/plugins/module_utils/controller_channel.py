"""Bounded runner-owned controller capability channel."""

from __future__ import annotations

import os
import stat

from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical


def emit(value, acknowledge=False):
    if acknowledge:
        token = os.urandom(8).hex()
        value = dict(value, ack=token)
        expected = b"proceed " + token.encode("ascii") + b"\n"
    data = canonical(value) + b"\n"
    if len(data) > 65536:
        raise ValueError("protocol")
    try:
        pending = memoryview(data)
        while pending:
            pending = pending[os.write(3, pending) :]
    except BrokenPipeError:
        if acknowledge:
            raise ValueError("authorization") from None
    if acknowledge:
        response = bytearray()
        while len(response) <= len(expected) and not response.endswith(b"\n"):
            part = os.read(4, 1)
            if not part:
                break
            response.extend(part)
        if response != expected:
            raise ValueError("authorization")


def emit_progress(value, descriptor=3):
    """Try one bounded progress frame without changing the required pipe's flags."""
    data = canonical(value) + b"\n"
    if not stat.S_ISFIFO(os.fstat(descriptor).st_mode) or len(data) > 4096:
        raise ValueError("protocol progress")
    # Opening through proc gives this handle its own file status flags. A dup
    # would change the original descriptor's flags in every adapter process.
    fd = os.open("/proc/self/fd/%d" % descriptor, os.O_WRONLY | os.O_NONBLOCK | os.O_CLOEXEC)
    try:
        os.write(fd, data)
    except (BlockingIOError, BrokenPipeError):
        pass
    finally:
        os.close(fd)
