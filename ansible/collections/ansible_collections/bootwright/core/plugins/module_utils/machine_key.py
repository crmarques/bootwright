"""Install a single lifecycle public key with the account owner's rights."""

from __future__ import annotations

import fcntl
import os
import pwd
import re
import secrets
import stat
from contextlib import contextmanager


DIRECTORY = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
KEYS = "authorized_keys"
LIMIT = 4 * 1024 * 1024
RESULTS = ("present", "installed", "identity", "home", "directory", "file", "restricted")


def check(info):
    if info.st_uid != os.geteuid() or info.st_mode & 0o022:
        raise PermissionError


@contextmanager
def directory(path, parent=None):
    fd = os.open(path, DIRECTORY, dir_fd=parent)
    try:
        check(os.fstat(fd))
        yield fd
    finally:
        os.close(fd)


def read_keys(folder):
    try:
        fd = os.open(KEYS, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=folder)
    except FileNotFoundError:
        return b"", None
    with os.fdopen(fd, "rb") as src:
        info = os.fstat(fd)
        check(info)
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_size > LIMIT:
            raise PermissionError
        data = src.read(LIMIT + 1)
        if len(data) != info.st_size:
            raise PermissionError
        return data, (info.st_dev, info.st_ino, info.st_ctime_ns)


def append_key(folder, key):
    data, before = read_keys(folder)
    fields = key.split()
    for line in data.split(b"\n"):
        words = line.split()
        if not words or words[0].startswith(b"#"):
            continue
        if words[:2] == fields:
            return "present"
        if fields[1] in words:
            return "restricted"
    updated = data + (b"\n" if data and not data.endswith(b"\n") else b"") + key + b"\n"
    if len(updated) > LIMIT:
        raise PermissionError
    tmp = ".enroll-" + secrets.token_hex(12)
    fd = os.open(tmp, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600, dir_fd=folder)
    try:
        with os.fdopen(fd, "wb") as out:
            out.write(updated)
            out.flush()
            os.fsync(out.fileno())
        # Refuse any concurrent edit observed while staging.
        if read_keys(folder) != (data, before):
            raise PermissionError
        os.replace(tmp, KEYS, src_dir_fd=folder, dst_dir_fd=folder)
    finally:
        try:
            os.unlink(tmp, dir_fd=folder)
        except FileNotFoundError:
            pass
    os.fsync(folder)
    return "installed"


def install(home, key):
    stage = "home"
    try:
        with directory(home) as root:
            stage = "directory"
            try:
                os.mkdir(".ssh", 0o700, dir_fd=root)
            except FileExistsError:
                pass
            with directory(".ssh", root) as folder:
                stage = "file"
                fcntl.flock(folder, fcntl.LOCK_EX | fcntl.LOCK_NB)
                return append_key(folder, key)
    except OSError:
        return stage


def as_owner(user, uid, key):
    entry = pwd.getpwnam(user)
    if (entry.pw_name != user or entry.pw_uid != uid or (uid == 0) != (user == "root")
            or entry.pw_dir != ("/root" if uid == 0 else os.path.join("/home", user))
            or not re.fullmatch(r"[a-zA-Z_][a-zA-Z0-9_.-]*[$]?", user)
            or not re.fullmatch(r"[a-zA-Z0-9@.-]+ [A-Za-z0-9+/]+=*", key)):
        return "identity"
    os.setgroups([])
    os.setresgid(entry.pw_gid, entry.pw_gid, entry.pw_gid)
    os.setresuid(uid, uid, uid)
    return install(entry.pw_dir, key.encode("ascii"))


def enroll(user, uid, key):
    # Only the parent needs continued access to Ansible's private module
    # directory. The child permanently drops privileges before any file I/O.
    pid = os.fork()
    if pid == 0:
        result = "identity"
        try:
            result = as_owner(user, uid, key)
        finally:
            os._exit(RESULTS.index(result))
    _, status = os.waitpid(pid, 0)
    if os.WIFEXITED(status) and os.WEXITSTATUS(status) < len(RESULTS):
        return RESULTS[os.WEXITSTATUS(status)]
    return "identity"
