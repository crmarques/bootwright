"""Remove only the pinned installation's login and mark in one guest session."""
import json
import os
import pwd
import stat
import sys
from pathlib import Path


def release(home, uid, mark, expected, key):
    keys = home / ".ssh" / "authorized_keys"
    fields = key.encode().split()
    if len(fields) != 2 or not expected or keys.resolve(strict=True) != keys or mark.resolve(strict=True) != mark:
        raise ValueError("unverified access")
    if mark.read_text().strip() != expected:
        raise ValueError("foreign installation")
    # Use the existing inode to preserve SELinux labels, mode and ownership.
    with os.fdopen(os.open(keys, os.O_RDWR | os.O_NOFOLLOW | os.O_NONBLOCK), "r+b") as stream:
        meta = os.fstat(stream.fileno())
        if not stat.S_ISREG(meta.st_mode) or meta.st_nlink != 1 or meta.st_uid != uid or meta.st_size > 1048576:
            raise ValueError("unsafe login file")
        before = stream.read()
        after = b"".join(line for line in before.splitlines(True) if line.split()[:2] != fields)
        if before == after or fields[1] in after:
            raise ValueError("ambiguous lifecycle login")
        stream.seek(0)
        stream.write(after)
        stream.truncate()
        stream.flush()
        os.fsync(stream.fileno())
        if keys.read_bytes() != after or mark.read_text().strip() != expected:
            raise ValueError("access changed")
        mark.unlink()
        parent = os.open(mark.parent, os.O_DIRECTORY)
        try:
            os.fsync(parent)
        finally:
            os.close(parent)
        if os.path.lexists(mark) or keys.read_bytes() != after:
            raise ValueError("access remains")


if __name__ == "__main__":
    user, marker, login = json.load(sys.stdin)
    account = pwd.getpwnam(user)
    release(Path(account.pw_dir), account.pw_uid, Path("/etc/bootwright/install-marker.json"), marker, login)
    print("released")
