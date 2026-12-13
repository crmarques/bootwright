"""The provided-host adjustment ledger: Bootwright's own keyed records of what its blocks changed on a host it does not own.

One record per original apply operation and block lives in DIRECTORY as
<operation>-<block>.json, root-only canonical JSON, published atomically. It is
written before the block's first change and kept after success. Its stamp names
the context, the context's ownership identity and the original apply operation.

Scanning one family under its host lock classifies every record: own (this
stamp and block), history (released by a destroy) or foreign (any other
unreleased record). A foreign record refuses before any change, naming its
stamp; an unreadable one reads unknown and refuses. The rollback token adopts
foreign records, copying the rollback target of the first into this block's own
record before removing them, and moves an unreadable one aside under a hidden
name; it never deletes an unreadable file. History carries each setting's
oldest prior value into the next own record and is then removed.

A setting has a closed class and three values: prior (the owner's value before
any Bootwright record), found (what this apply read before changing) and
current (what this apply left). Values are bounded scalars; a file is reported
by its digest. Restore bytes stay under restore and are never reported.

Release marks the own record released and is idempotent; it never touches a
setting. The lock is exclusion only: it is held across the scan, the publish
and the host change, and a held lock refuses busy even with the token.
"""

from __future__ import annotations

import json
import os
import re
import stat

from ansible_collections.bootwright.core.plugins.module_utils import atomic_publish, host_lock
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical

DIRECTORY = "/etc/bootwright/provided"
VERSION = "provided-ledger-v1"
FAMILIES = ("time", "registration", "update", "firewall", "hostname")
CLASSES = ("setting", "package", "unit", "file", "access")
STATES = ("pending", "applied", "released")
RECORD_KEYS = frozenset(("version", "family", "stamp", "block", "request", "generation", "state", "settings", "restore", "released", "adopted"))
STAMP_KEYS = frozenset(("context", "ownership", "operation"))
SETTING_KEYS = frozenset(("key", "class", "prior", "found", "current"))
CONTEXT = re.compile(r"[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?")
OWNERSHIP = re.compile(r"ctx-[0-9a-f]{32}")
OPERATION = re.compile(r"op-[0-9a-f]{32}")
BLOCK = re.compile(r"[a-z0-9][a-z0-9-]{0,190}")
HOLDER = re.compile(r"[a-z0-9-]{1,63}/ctx-[0-9a-f]{32}/op-[0-9a-f]{32}")
DIGEST = re.compile(r"[0-9a-f]{64}")
SETTING = re.compile(r"[a-z0-9][a-z0-9._/@-]{0,127}")
MAX_RECORD = 1 << 23
MAX_RECORDS = 256
MAX_SETTINGS = 64
MAX_VALUE = 256
MAX_ADOPTED = 16
DIRECTORY_FLAGS = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC
READ_FLAGS = os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK


class Refused(Exception):
    """A closed ledger refusal: <family>-record-foreign, -busy or -unknown; the detail names a stamp or a cause, never a host value."""

    def __init__(self, reason, detail=""):
        super().__init__(reason)
        self.reason = reason
        self.detail = detail


def stamp_of(context, ownership, operation):
    """The validated stamp of one block's original apply; anything else is no stamp and refuses before the host is read."""
    if not (isinstance(context, str) and CONTEXT.fullmatch(context) and isinstance(ownership, str) and OWNERSHIP.fullmatch(ownership)
            and isinstance(operation, str) and OPERATION.fullmatch(operation)):
        raise ValueError("a provided-host record needs a context, an ownership identity and an original apply operation")
    return {"context": context, "ownership": ownership, "operation": operation}


def holder_of(busy):
    """The busy lock's holder label when it is a stamp this module wrote, else empty: the label is advisory host text."""
    holder = busy.holder
    return holder if HOLDER.fullmatch(holder) else ""


def same_owner(left, right):
    """Whether two stamps name one ownership identity and original apply operation; a renamed context keeps its records."""
    return left["ownership"] == right["ownership"] and left["operation"] == right["operation"]


def named(stamp):
    return "%s/%s/%s" % (stamp["context"], stamp["ownership"], stamp["operation"])


def valid_value(value):
    if value is None or isinstance(value, bool) or type(value) is int:  # pylint: disable=unidiomatic-typecheck
        return True
    return isinstance(value, str) and len(value) <= MAX_VALUE and "\0" not in value


def found_text(value):
    """A found text as the record keeps it: itself when it fits, else its escaped form cut to the bound, so a prior value is never lost to null."""
    if value is None or valid_value(value):
        return value
    escaped = str(value).encode("unicode_escape").decode("ascii")
    return escaped if len(escaped) <= MAX_VALUE else escaped[:MAX_VALUE - 3] + "..."


def valid_stamp(value):
    return (isinstance(value, dict) and set(value) == STAMP_KEYS and isinstance(value["context"], str) and CONTEXT.fullmatch(value["context"])
            and isinstance(value["ownership"], str) and OWNERSHIP.fullmatch(value["ownership"])
            and isinstance(value["operation"], str) and OPERATION.fullmatch(value["operation"]))


def valid_settings(settings):
    if not isinstance(settings, list) or len(settings) > MAX_SETTINGS:
        return False
    keys = []
    for item in settings:
        if not isinstance(item, dict) or set(item) != SETTING_KEYS or not isinstance(item["key"], str) or not SETTING.fullmatch(item["key"]):
            return False
        if item["class"] not in CLASSES or not all(valid_value(item[part]) for part in ("prior", "found", "current")):
            return False
        keys.append(item["key"])
    return len(set(keys)) == len(keys)


def checked(value):
    """The record, or None when it is not one this version wrote."""
    if not isinstance(value, dict) or set(value) != RECORD_KEYS or value["version"] != VERSION or value["family"] not in FAMILIES:
        return None
    if not valid_stamp(value["stamp"]) or not isinstance(value["block"], str) or not BLOCK.fullmatch(value["block"]):
        return None
    if not isinstance(value["request"], str) or not DIGEST.fullmatch(value["request"]) or value["state"] not in STATES:
        return None
    if type(value["generation"]) is not int or not 0 < value["generation"] < 1 << 31:  # pylint: disable=unidiomatic-typecheck
        return None
    if not valid_settings(value["settings"]) or not isinstance(value["restore"], dict):
        return None
    released = value["released"]
    if (released is None) != (value["state"] != "released") or released is not None and not (isinstance(released, str) and OPERATION.fullmatch(released)):
        return None
    adopted = value["adopted"]
    if not isinstance(adopted, list) or len(adopted) > MAX_ADOPTED or not all(valid_stamp(item) for item in adopted):
        return None
    return value


def record_name(operation, block):
    return "%s-%s.json" % (operation, block)


def open_directory(path, owner, create):
    """The record directory, root-only and opened without following a link; create makes it 0700 when it is absent."""
    if create:
        os.makedirs(os.path.dirname(path), 0o700, exist_ok=True)
        try:
            os.mkdir(path, 0o700)
        except FileExistsError:
            pass
    descriptor = os.open(path, DIRECTORY_FLAGS)
    status = os.fstat(descriptor)
    if status.st_uid != owner or status.st_mode & 0o077:
        os.close(descriptor)
        raise OSError("the provided-host record directory is not root-only")
    return descriptor


def read_at(held, name, owner):
    """The record at name, or None when its file is not one this version wrote; absent raises FileNotFoundError."""
    descriptor = os.open(name, READ_FLAGS, dir_fd=held)
    try:
        status = os.fstat(descriptor)
        if not stat.S_ISREG(status.st_mode) or status.st_uid != owner or status.st_mode & 0o077 or status.st_size > MAX_RECORD:
            return None
        data = os.read(descriptor, MAX_RECORD + 1)
    finally:
        os.close(descriptor)
    try:
        return checked(json.loads(data.decode("utf-8"))) if len(data) <= MAX_RECORD else None
    except (ValueError, UnicodeError):
        return None


def valid_projection(settings):
    """Whether a released record's reported settings are a projection this module makes."""
    if not isinstance(settings, list) or len(settings) > MAX_SETTINGS:
        return False
    keys = set(("key", "class", "prior", "current"))
    return all(isinstance(item, dict) and set(item) == keys and isinstance(item["key"], str) and SETTING.fullmatch(item["key"])
               and item["class"] in CLASSES and valid_value(item["prior"]) and valid_value(item["current"]) for item in settings)


def projection(record):
    """The reportable part of a record's settings: key, class, prior and current, never restore bytes."""
    return [{"key": item["key"], "class": item["class"], "prior": item["prior"], "current": item["current"]} for item in record["settings"]]


def read_own(family, stamp, block, directory=DIRECTORY, owner=0):
    """The own record for an observation, which takes no lock: None when absent; an unreadable one refuses unknown."""
    try:
        held = open_directory(directory, owner, False)
    except FileNotFoundError:
        return None
    except OSError:
        raise Refused(family + "-record-unknown", "directory") from None
    try:
        record = read_at(held, record_name(stamp["operation"], block), owner)
    except FileNotFoundError:
        return None
    except OSError:
        raise Refused(family + "-record-unknown", "record") from None
    finally:
        os.close(held)
    if record is None or record["family"] != family or not same_owner(record["stamp"], stamp) or record["block"] != block:
        raise Refused(family + "-record-unknown", "record")
    return record


class Ledger:
    """One family's records on this host, held under the family's lock for one block's step."""

    def __init__(self, family, stamp, block, request, rollback=False, directory=DIRECTORY, lock_root=host_lock.ROOT, owner=0):
        if family not in FAMILIES or not valid_stamp(stamp) or not isinstance(block, str) or not BLOCK.fullmatch(block):
            raise ValueError("a provided-host ledger needs a family, a stamp and a block")
        if not isinstance(request, str) or not DIGEST.fullmatch(request):
            raise ValueError("a provided-host ledger needs the frozen request digest")
        self.family, self.stamp, self.block, self.request, self.rollback = family, dict(stamp), block, request, rollback
        self.directory, self.lock_root, self.owner = directory, lock_root, owner
        self.name = record_name(stamp["operation"], block)
        self.held = None
        self.lock = None
        self.own = None
        self.history = []
        self.foreign = []
        self.unreadable = []

    def refused(self, kind, detail=""):
        return Refused("%s-record-%s" % (self.family, kind), detail)

    def __enter__(self):
        try:
            self.lock = host_lock.take("provided-%s.lock" % self.family, named(self.stamp)[:host_lock.HOLDER_BOUND], 0.0, False, self.lock_root)
        except host_lock.Busy as busy:
            raise self.refused("busy", holder_of(busy)) from None
        except (host_lock.Unsafe, OSError):
            raise self.refused("unknown", "lock") from None
        try:
            try:
                self.held = open_directory(self.directory, self.owner, False)
            except FileNotFoundError:
                return self
            self.scan()
        except Refused:
            self.close()
            raise
        except OSError:
            self.close()
            raise self.refused("unknown", "directory") from None
        return self

    def __exit__(self, *_):
        self.close()
        return False

    def close(self):
        if self.held is not None:
            os.close(self.held)
            self.held = None
        if self.lock is not None:
            host_lock.release(self.lock)
            self.lock = None

    def scan(self):
        names = sorted(name for name in os.listdir(self.held) if not name.startswith("."))
        if len(names) > MAX_RECORDS:
            raise self.refused("unknown", "count")
        for name in names:
            try:
                record = read_at(self.held, name, self.owner)
            except FileNotFoundError:
                continue
            except OSError:
                record = None
            if record is None or record_name(record["stamp"]["operation"], record["block"]) != name:
                self.unreadable.append(name)
            elif record["family"] != self.family:
                continue
            elif name == self.name and same_owner(record["stamp"], self.stamp):
                self.own = record
            elif record["state"] == "released":
                self.history.append((name, record))
            else:
                self.foreign.append((name, record))
        self.admit()
        if self.own is not None and self.own["request"] != self.request:
            self.publish(dict(self.own, request=self.request))

    def admit(self):
        """Refuse an unreadable or foreign record before any change, unless the rollback token moves or adopts it."""
        if self.unreadable and not self.rollback:
            raise self.refused("unknown", "record")
        if self.foreign and not self.rollback:
            raise self.refused("foreign", ", ".join(named(entry[1]["stamp"]) for entry in self.foreign)[:MAX_VALUE])
        if self.unreadable:
            self.move_aside()

    def move_aside(self):
        """Move unreadable records aside under every other family's lock too: an unreadable record names no family."""
        held = []
        try:
            for family in FAMILIES:
                if family != self.family:
                    held.append(host_lock.take("provided-%s.lock" % family, named(self.stamp)[:host_lock.HOLDER_BOUND], 0.0, False, self.lock_root))
            for index, name in enumerate(self.unreadable):
                os.rename(name, ".aside-%s-%s-%d.json" % (self.stamp["operation"], self.block, index), src_dir_fd=self.held, dst_dir_fd=self.held)
            os.fsync(self.held)
        except host_lock.Busy as busy:
            raise self.refused("busy", holder_of(busy)) from None
        except host_lock.Unsafe:
            raise self.refused("unknown", "lock") from None
        finally:
            for descriptor in held:
                host_lock.release(descriptor)
        self.unreadable = []

    def prior_of(self, key, found):
        """The oldest prior value of one setting key the history holds, else what this apply found."""
        for record in sorted((entry[1] for entry in self.history), key=lambda record: record["generation"]):
            for item in record["settings"]:
                if item["key"] == key:
                    return item["prior"]
        return found

    def publish(self, record):
        data = canonical(record)
        if len(data) > MAX_RECORD:
            raise self.refused("unknown", "size")
        try:
            if self.held is None:
                self.held = open_directory(self.directory, self.owner, True)
            atomic_publish.publish(self.held, self.name, data, 0o600, prefix=".provided-ledger-")
        except (OSError, ValueError):
            raise self.refused("unknown", "publish") from None
        self.own = record

    def begin(self, settings, restore):
        """Write the own record before the first change: settings maps each declared key to (class, found value).

        An own record already present is resumed and returned unchanged, so its found values and restore stay the rollback
        target. Adopted foreign records lend the first one's found values and restore, and are removed once this record holds them."""
        if self.own is not None:
            return self.own
        adopted = [entry[1] for entry in self.foreign]
        source = next((record for record in adopted if record["family"] == self.family), None)
        found = {item["key"]: item["found"] for item in source["settings"]} if source is not None else {}
        entries = []
        for key in sorted(settings):
            kind, value = settings[key]
            if kind not in CLASSES or not SETTING.fullmatch(key) or not valid_value(value):
                raise ValueError("a provided-host setting has a closed class, a bounded key and a bounded value")
            before = found.get(key, value)
            entries.append({"key": key, "class": kind, "prior": self.prior_of(key, before), "found": before, "current": before})
        generations = [entry[1]["generation"] for entry in self.history] + [record["generation"] for record in adopted]
        record = {
            "version": VERSION, "family": self.family, "stamp": self.stamp, "block": self.block, "request": self.request,
            "generation": max(generations, default=0) + 1, "state": "pending", "settings": entries,
            "restore": dict(source["restore"]) if source is not None else dict(restore), "released": None,
            "adopted": [record["stamp"] for record in adopted][:MAX_ADOPTED],
        }
        self.publish(record)
        self.forget([entry[0] for entry in self.history + self.foreign if entry[0] != self.name])
        self.history, self.foreign = [], []
        return record

    def forget(self, names):
        for name in names:
            try:
                os.unlink(name, dir_fd=self.held)
            except FileNotFoundError:
                pass
            except OSError:
                raise self.refused("unknown", "history") from None
        if names and self.held is not None:
            os.fsync(self.held)

    def amend(self, restore=None, pending=False):
        """Replace the own record's restore, or return an applied record to pending before a further change."""
        record = dict(self.own)
        if restore is not None:
            record["restore"] = dict(restore)
        if pending:
            record["state"] = "pending"
        self.publish(record)
        return record

    def settle(self, current):
        """Mark the own record applied with the values this apply left; current maps declared keys to bounded values."""
        record = dict(self.own)
        settings = []
        for item in record["settings"]:
            value = current.get(item["key"], item["current"])
            if not valid_value(value):
                raise ValueError("a provided-host setting value is bounded")
            settings.append(dict(item, current=value))
        record.update(settings=settings, state="applied")
        self.publish(record)
        return record


def release(family, stamp, block, operation, directory=DIRECTORY, lock_root=host_lock.ROOT, owner=0):
    """Mark one block's own record released by a destroy operation and report its settings; repeating it repeats the answer.

    No setting on the host changes. An empty operation only reads, without the lock: a removal's observation writes nothing.
    An absent record releases nothing; one that is not this block's own reads unknown."""
    if family not in FAMILIES or not valid_stamp(stamp) or not isinstance(operation, str) or operation and not OPERATION.fullmatch(operation):
        raise ValueError("a provided-host release needs a family, a stamp and the destroy operation")
    if not isinstance(block, str) or not BLOCK.fullmatch(block):
        raise ValueError("a provided-host release needs its block")
    if not operation:
        record = read_own(family, stamp, block, directory, owner)
        if record is None:
            return {"released": False, "held": False, "settings": []}
        return {"released": record["state"] == "released", "held": record["state"] != "released", "settings": projection(record)}
    try:
        lock = host_lock.take("provided-%s.lock" % family, named(stamp)[:host_lock.HOLDER_BOUND], 0.0, False, lock_root)
    except host_lock.Busy as busy:
        raise Refused(family + "-record-busy", holder_of(busy)) from None
    except (host_lock.Unsafe, OSError):
        raise Refused(family + "-record-unknown", "lock") from None
    try:
        return released_under_lock(family, stamp, block, operation, directory, owner)
    finally:
        host_lock.release(lock)


def released_under_lock(family, stamp, block, operation, directory, owner):
    unknown = Refused(family + "-record-unknown", "record")
    try:
        held = open_directory(directory, owner, False)
    except FileNotFoundError:
        return {"released": False, "held": False, "settings": []}
    except OSError:
        raise unknown from None
    name = record_name(stamp["operation"], block)
    try:
        try:
            record = read_at(held, name, owner)
        except FileNotFoundError:
            return {"released": False, "held": False, "settings": []}
        except OSError:
            raise unknown from None
        if record is None or record["family"] != family or not same_owner(record["stamp"], stamp) or record["block"] != block:
            raise unknown
        if record["state"] != "released":
            record = dict(record, state="released", released=operation)
            try:
                atomic_publish.publish(held, name, canonical(record), 0o600, prefix=".provided-ledger-")
            except (OSError, ValueError):
                raise unknown from None
        return {"released": True, "held": False, "settings": projection(record)}
    finally:
        os.close(held)
