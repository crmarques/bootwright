"""One package transaction on a host this collection does not own, under the host-packages lock, recording the exact set it added.

Every transaction of this collection that installs packages on such a host, whatever
tool runs it (dnf for a libvirt provider host, a vendor preflight for a Ceph
host), runs through record_added: it takes the host-wide lock
host-packages.lock, bounded by a wait, reads the installed set, writes a
pending attempt row carrying that before set, runs the transaction, reads the
set again and settles the row with the added set, every package of the after
set the before set lacked, joined with what earlier attempts of the same
owner added. The lock is held only across these reads, the row writes and the
transaction, never across the rest of a step.

A pending row found at the start is an attempt cut off or whose answer was
lost: its before set stays the reference, the transaction runs again, being
idempotent, and the added set is computed from that row, never from a fresh
read, so a kill at any point leaves the record exact. A package present before
an attempt is never recorded as added.

The row lives in a journal the caller owns, an object with read() answering
the row or None and write(row) publishing it durably; FileJournal is one such
journal, a root-only file. A busy lock refuses Busy naming its holder label,
which is advisory text from the host.
"""

from __future__ import annotations

import hashlib
import json
import os
import re
import stat

from ansible_collections.bootwright.core.plugins.module_utils import atomic_publish, bounded_process, host_lock
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical

LOCK = "host-packages.lock"
VERSION = "host-packages-attempt-v1"
WAIT = 600.0
RPM = "/usr/bin/rpm"
QUERY = [RPM, "--query", "--all", "--queryformat", "%{NAME}.%{ARCH} %{EPOCHNUM}:%{VERSION}-%{RELEASE}\\n"]
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C"}
QUERY_TIMEOUT = 300
MAX_PACKAGES = 1 << 14
MAX_ROW = 1 << 21
# rpm prints the arch of an imported signing key (gpg-pubkey) as "(none)". A
# key a transaction imported is something it added, so it is kept in the sets.
PACKAGE = re.compile(r"[A-Za-z0-9_.+-]{1,256}\.(?:[A-Za-z0-9_]{1,32}|\(none\)) [0-9]{1,10}:[A-Za-z0-9_.+~^-]{1,256}")
STATES = ("pending", "complete")
ROW_KEYS = frozenset(("version", "state", "before", "added"))
READ = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC
DIRECTORY = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC


class Busy(Exception):
    """Another holder held host-packages.lock past the wait; holder is its advisory label or empty."""

    def __init__(self, holder=""):
        super().__init__("host-packages-busy")
        self.holder = holder


class Unknown(Exception):
    """The installed set, the lock or the journal could not be read or written; cause is a closed word.

    path names a journal file whose row this version cannot read, which the operator removes; never its content."""

    def __init__(self, cause, path=""):
        super().__init__(cause)
        self.cause, self.path = cause, path


def checked_set(values):
    if not isinstance(values, list) or len(values) > MAX_PACKAGES or values != sorted(set(values)):
        return None
    return values if all(isinstance(value, str) and PACKAGE.fullmatch(value) for value in values) else None


def checked_row(row):
    """The row, or None when it is not one this version wrote."""
    if not isinstance(row, dict) or set(row) != ROW_KEYS or row["version"] != VERSION or row["state"] not in STATES:
        return None
    if checked_set(row["before"]) is None or checked_set(row["added"]) is None:
        return None
    return row


def installed():
    """The installed set, one `name.arch epoch:version-release` entry per package, read through rpm with no shell."""
    try:
        result = bounded_process.run(QUERY, timeout=QUERY_TIMEOUT, environment=ENVIRONMENT)
    except bounded_process.Failure:
        raise Unknown("inventory") from None
    if result.code != 0:
        raise Unknown("inventory")
    return parsed(result.stdout)


def parsed(output):
    if isinstance(output, bytes):
        output = output.decode("utf-8", "replace")
    entries = sorted({line for line in output.splitlines() if line})
    if len(entries) > MAX_PACKAGES or not all(PACKAGE.fullmatch(entry) for entry in entries):
        raise Unknown("inventory")
    return entries


def identity(entry):
    """What makes a package the same one across an upgrade: name.arch; each signing key is its own entry."""
    name = entry.split(" ", 1)[0]
    return entry if name.endswith(".(none)") else name


def added_since(before, after, earlier):
    keys = {identity(entry) for entry in before}
    return sorted(set(earlier) | {entry for entry in after if identity(entry) not in keys})


def record_added(journal, holder, transaction, inventory=installed, wait=WAIT, lock_root=host_lock.ROOT):
    """Run one transaction under host-packages.lock and answer the settled row: its added set and state complete.

    transaction() performs the install and raises on failure, which leaves the
    row pending for the next attempt. inventory() answers the installed set."""
    try:
        lock = host_lock.take(LOCK, holder, wait, False, lock_root)
    except host_lock.Busy as busy:
        raise Busy(busy.holder) from None
    except (host_lock.Unsafe, OSError):
        raise Unknown("lock") from None
    try:
        row = journal.read()
        earlier = row["added"] if row is not None else []
        if row is not None and row["state"] == "pending":
            before = row["before"]
        else:
            before = inventory()
            journal.write({"version": VERSION, "state": "pending", "before": before, "added": earlier})
        transaction()
        settled = {"version": VERSION, "state": "complete", "before": [], "added": added_since(before, inventory(), earlier)}
        journal.write(settled)
        return settled
    finally:
        host_lock.release(lock)


class FileJournal:
    """One root-only attempt row file, name under directory, published atomically and read without following a link."""

    def __init__(self, directory, name, owner=0, check=checked_row):
        if os.path.basename(name) != name or not name.endswith(".json") or name.startswith("."):
            raise ValueError("a journal names one visible JSON file of its directory")
        self.directory, self.name, self.owner, self.check = directory, name, owner, check

    def held(self, create):
        if create:
            os.makedirs(os.path.dirname(self.directory), 0o700, exist_ok=True)
            try:
                os.mkdir(self.directory, 0o700)
            except FileExistsError:
                pass
        descriptor = os.open(self.directory, DIRECTORY)
        info = os.fstat(descriptor)
        if info.st_uid != self.owner or stat.S_IMODE(info.st_mode) & 0o077:
            os.close(descriptor)
            raise Unknown("journal")
        return descriptor

    def read(self):
        try:
            held = self.held(False)
        except FileNotFoundError:
            return None
        except OSError:
            raise Unknown("journal") from None
        try:
            descriptor = os.open(self.name, READ, dir_fd=held)
        except FileNotFoundError:
            return None
        except OSError:
            raise Unknown("journal") from None
        finally:
            os.close(held)
        try:
            info = os.fstat(descriptor)
            if not stat.S_ISREG(info.st_mode) or info.st_uid != self.owner or stat.S_IMODE(info.st_mode) & 0o077 or info.st_size > MAX_ROW:
                raise Unknown("journal")
            data = os.read(descriptor, MAX_ROW + 1)
        finally:
            os.close(descriptor)
        try:
            row = self.check(json.loads(data.decode("utf-8")))
        except (ValueError, UnicodeError):
            row = None
        if row is None:
            raise Unknown("journal", os.path.join(self.directory, self.name))
        return row

    def write(self, row):
        if self.check(row) is None:
            raise ValueError("a journal row this version writes")
        try:
            held = self.held(True)
            try:
                stage = ".journal-%s-" % hashlib.sha256(self.name.encode()).hexdigest()[:16]
                for entry in os.listdir(held):
                    if entry.startswith(stage) and stat.S_ISREG(os.stat(entry, dir_fd=held, follow_symlinks=False).st_mode):
                        os.unlink(entry, dir_fd=held)
                atomic_publish.publish(held, self.name, canonical(row), 0o600, stage)
            finally:
                os.close(held)
        except OSError:
            raise Unknown("journal") from None

    def remove(self):
        """Remove the row and answer what it held, or None when there was none; the directory stays."""
        row = self.read()
        if row is None:
            return None
        held = self.held(False)
        try:
            os.unlink(self.name, dir_fd=held)
            os.fsync(held)
        finally:
            os.close(held)
        return row
