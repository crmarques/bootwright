"""Converge chrony on one provided RHEL host onto its declared time servers and prove its clock synchronized."""

from __future__ import annotations

import base64
import binascii
import hashlib
import os
import re
import stat
import time

from ansible_collections.bootwright.core.plugins.module_utils import atomic_publish, bounded_process, host_lock, provided_ledger

CONF = "/etc/chrony.conf"
SYSTEMCTL = "/usr/bin/systemctl"
RPM = "/usr/bin/rpm"
DNF = "/usr/bin/dnf"
TIMEDATECTL = "/usr/bin/timedatectl"
CHRONYC = "/usr/bin/chronyc"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C"}
COMMAND_TIMEOUT = 60
PACKAGE_TIMEOUT = 300
PROOF_SECONDS = 180
POLL_SECONDS = 5
MAX_CONF = 64 * 1024
MAX_OUTPUT = 64 * 1024
MAX_DETAIL = 160
MAX_SERVERS = 256
DEFAULT_MODE = 0o644
DIGEST = re.compile(r"[0-9a-f]{64}")
SERVER = re.compile(r"[A-Za-z0-9:][A-Za-z0-9.:-]{0,252}")
SOURCE = re.compile(r"[\^=#][*+\-?x~] +(\S+) +\d+ +\d+ +([0-7]+) ")
OPERATIONS = ("apply", "observe", "release", "inspect")
STATES = ("absent", "partial", "complete", "unknown", "released", "held")
REFUSALS = ("time-service-conflict", "time-package", "time-config", "time-unproved", "time-unavailable",
            "time-record-foreign", "time-record-busy", "time-record-unknown")
CONFLICTS = ("systemd-timesyncd.service", "ntpd.service", "ntpsec.service", "openntpd.service", "timemaster.service")
SOURCE_DIRECTIVES = (b"server", b"pool", b"peer")
ENABLED = ("enabled", "enabled-runtime")
ACTIVE = ("active", "activating", "reloading")
MODES = {"^": "s", "=": "p", "#": "l"}
MARKS = {"*": "S", "+": "C", "-": "N", "?": "U", "x": "F", "~": "V"}
RESTORE_KEYS = frozenset(("file", "mode", "uid", "gid", "label", "enabled", "active"))


class Refused(Exception):
    """A closed refusal; the detail is a closed cause or unit name and never a value from the host."""

    def __init__(self, reason, detail=""):
        super().__init__(reason)
        self.reason = reason
        self.detail = detail


def valid_servers(servers):
    return (isinstance(servers, list) and 0 < len(servers) <= MAX_SERVERS and len(set(servers)) == len(servers)
            and all(isinstance(server, str) and SERVER.fullmatch(server) for server in servers))


def rewritten(current, servers):
    """The chrony configuration with its server, pool and peer lines replaced by the declared servers.

    The declared lines stand at the first removed line, or at the start when there was none; every other line stays as it is."""
    lines = current.splitlines(keepends=True)
    declared = [b"server " + server.encode("ascii") + b" iburst\n" for server in servers]
    kept, position = [], None
    for line in lines:
        words = line.split(None, 1)
        if words and words[0].lower() in SOURCE_DIRECTIVES:
            if position is None:
                position = len(kept)
            continue
        kept.append(line)
    if position is None:
        position = 0
    return b"".join(kept[:position] + declared + kept[position:])


def sources_detail(output):
    """The sources chronyc lists as address@mode, state and reach letters and digits, joined by underscores within MAX_DETAIL."""
    entries = []
    for line in output.splitlines():
        found = SOURCE.match(line)
        if not found or line[1] not in MARKS or not re.fullmatch(r"[0-9A-Za-z.:-]{1,253}", found.group(1)):
            continue
        entries.append("%s@%s%s%s" % (found.group(1), MODES[line[0]], MARKS[line[1]], found.group(2)[:3]))
    if not entries:
        return "none"
    detail = ""
    for entry in entries:
        joined = detail + ("_" if detail else "") + entry
        if len(joined) > MAX_DETAIL:
            break
        detail = joined
    return detail or "none"


class Host:
    """One provided host's chrony files and commands; every dependency is injectable."""

    def __init__(self, run=None, conf=CONF, directory=provided_ledger.DIRECTORY, owner=0, monotonic=time.monotonic, sleep=time.sleep,
                 lock_root=host_lock.ROOT):
        self.run = run if run is not None else self.bounded
        self.conf = conf
        self.directory = directory
        self.lock_root = lock_root
        self.owner = owner
        self.monotonic = monotonic
        self.sleep = sleep

    @staticmethod
    def bounded(argv, timeout):
        """The exit code and standard output of one command, or None when it could not start or outran its time."""
        try:
            result = bounded_process.run(argv, timeout=timeout, limit=MAX_OUTPUT, environment=dict(ENVIRONMENT), cwd="/")
        except bounded_process.Failure:
            return None
        return result.code, result.stdout.decode("utf-8", "replace").strip()

    def command(self, argv, timeout=COMMAND_TIMEOUT):
        answer = self.run(argv, timeout)
        if answer is None:
            raise Refused("time-unavailable", "command")
        return answer

    def succeed(self, argv, timeout=COMMAND_TIMEOUT):
        if self.command(argv, timeout)[0] != 0:
            raise Refused("time-unavailable", "command")

    def unit_enabled(self, unit):
        return self.command([SYSTEMCTL, "is-enabled", unit])[1] in ENABLED

    def unit_active(self, unit):
        return self.command([SYSTEMCTL, "is-active", unit])[1] in ACTIVE

    def reject_conflicts(self):
        for unit in CONFLICTS:
            if self.unit_enabled(unit) or self.unit_active(unit):
                raise Refused("time-service-conflict", unit)

    def chronyd(self):
        return self.unit_enabled("chronyd"), self.unit_active("chronyd")

    def installed(self):
        return self.command([RPM, "-q", "chrony"])[0] == 0

    def install(self):
        answer = self.run([DNF, "-y", "install", "chrony"], PACKAGE_TIMEOUT)
        if answer is None or answer[0] != 0:
            raise Refused("time-package")

    def read_conf(self):
        """The file's bytes, mode, owner, group and SELinux label; every part None for an absent file.

        A link, a file that is not regular or one larger than MAX_CONF refuses before any change."""
        try:
            descriptor = os.open(self.conf, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK)
        except FileNotFoundError:
            return {"data": None, "mode": DEFAULT_MODE, "uid": self.owner, "gid": self.owner, "label": None}
        except OSError as failure:
            raise Refused("time-config" if os.path.islink(self.conf) else "time-unavailable", "file") from failure
        try:
            status = os.fstat(descriptor)
            if not stat.S_ISREG(status.st_mode) or status.st_size > MAX_CONF:
                raise Refused("time-config")
            data = os.read(descriptor, MAX_CONF + 1)
            if len(data) > MAX_CONF:
                raise Refused("time-config")
            try:
                label = os.getxattr(descriptor, "security.selinux")
            except OSError:
                label = None
        except OSError as failure:
            raise Refused("time-unavailable", "file") from failure
        finally:
            os.close(descriptor)
        return {"data": data, "mode": stat.S_IMODE(status.st_mode), "uid": status.st_uid, "gid": status.st_gid, "label": label}

    def write_conf(self, data, mode, uid, gid, label):
        try:
            atomic_publish.publish(os.path.dirname(self.conf), os.path.basename(self.conf), data, mode,
                                   prefix=".provided-time-", owner=(uid, gid), label=label)
        except (OSError, ValueError) as failure:
            raise Refused("time-unavailable", "file") from failure

    def remove_conf(self):
        try:
            os.unlink(self.conf)
            descriptor = os.open(os.path.dirname(self.conf), os.O_RDONLY | os.O_DIRECTORY | os.O_CLOEXEC)
            try:
                os.fsync(descriptor)
            finally:
                os.close(descriptor)
        except FileNotFoundError:
            pass
        except OSError as failure:
            raise Refused("time-unavailable", "file") from failure

    def synchronized(self):
        code, output = self.command([TIMEDATECTL, "show", "--property=NTPSynchronized", "--value"])
        if code != 0:
            raise Refused("time-unavailable", "command")
        return output == "yes"

    def await_sync(self):
        """Whether the clock reports synchronized within PROOF_SECONDS, read every POLL_SECONDS."""
        deadline = self.monotonic() + PROOF_SECONDS
        while True:
            if self.synchronized():
                return True
            if self.monotonic() + POLL_SECONDS > deadline:
                return False
            self.sleep(POLL_SECONDS)

    def sources(self):
        answer = self.run([CHRONYC, "-n", "sources"], COMMAND_TIMEOUT)
        if answer is None or answer[0] != 0:
            return "unavailable"
        return sources_detail(answer[1])

    def ledger(self, stamp, block, digest, rollback):
        return provided_ledger.Ledger("time", stamp, block, digest, rollback, self.directory, self.lock_root, self.owner)

    def restore(self, restore):
        """Return the file and chronyd to the recorded state."""
        current = self.read_conf()
        data, label = decoded_restore(restore)
        if data is None:
            self.remove_conf()
        elif current["data"] != data:
            self.write_conf(data, restore["mode"], restore["uid"], restore["gid"], label)
        self.succeed([SYSTEMCTL, "enable" if restore["enabled"] else "disable", "chronyd"])
        self.succeed([SYSTEMCTL, "restart" if restore["active"] else "stop", "chronyd"])

    def rollback(self, restore):
        """Restore the own record's before-state; the record stays pending, so the next apply of this block resumes it."""
        try:
            self.restore(restore)
        except Refused:
            raise Refused("time-unavailable", "restore") from None

    def observe(self, servers, stamp, block):
        """What the host holds of the time block; a read the host did not answer is `unknown`, never no effect.

        A link, a file that is not regular or one too large is no file this
        block wrote, so it reads as the file the block never rewrote."""
        unknown = {"changed": False, "state": "unknown", "postcondition": False, "recorded": True}
        try:
            own = provided_ledger.read_own("time", stamp, block, self.directory, self.owner)
            outstanding = own is not None and own["state"] == "pending"
            current = self.read_conf()
        except provided_ledger.Refused:
            return unknown
        except Refused as refused:
            if refused.reason != "time-config":
                return unknown
            current = None
        if current is None or current["data"] != rewritten(current["data"] or b"", servers):
            return {"changed": False, "state": "partial" if outstanding else "absent", "postcondition": False, "recorded": own is not None}
        try:
            enabled, active = self.chronyd()
            holds = enabled and active and self.synchronized()
        except Refused:
            return unknown
        holds = holds and not outstanding
        return {"changed": False, "state": "complete" if holds else "partial", "postcondition": holds, "recorded": own is not None}

    def apply(self, servers, digest, stamp, block, rollback=False):
        self.reject_conflicts()
        self.read_conf()
        with self.ledger(stamp, block, digest, rollback) as ledger:
            return self.converge(ledger, servers)

    def converge(self, ledger, servers):
        installed = self.installed()
        current = self.read_conf()
        enabled, active = self.chronyd()
        own = ledger.own
        outstanding = own is not None and own["state"] == "pending"
        changed = not installed or rewritten(current["data"] or b"", servers) != (current["data"] or b"") or not (enabled and active) or outstanding
        if own is None and (changed or ledger.foreign):
            ledger.begin(settings_of(installed, current, enabled, active), restore_of(current, enabled, active))
        if changed:
            if own is not None and own["state"] == "applied":
                ledger.amend(restore_of(current, enabled, active), pending=True)
            if not installed:
                self.install()
                current = self.read_conf()
                if own is None and not ledger.own["adopted"]:
                    ledger.amend(restore_of(current, enabled, active))
            wanted = rewritten(current["data"] or b"", servers)
            if wanted != (current["data"] or b""):
                self.write_conf(wanted, current["mode"], current["uid"], current["gid"], current["label"])
            self.succeed([SYSTEMCTL, "enable", "chronyd"])
            self.succeed([SYSTEMCTL, "restart", "chronyd"])
        if not self.await_sync():
            detail = self.sources()
            if ledger.own is not None:
                self.rollback(ledger.own["restore"])
            raise Refused("time-unproved", detail)
        if ledger.own is not None and ledger.own["state"] == "pending":
            ledger.settle({"chrony": True, "chrony.conf": file_digest(self.read_conf()["data"]), "chronyd.enabled": True, "chronyd.active": True})
        return {"changed": changed, "state": "complete", "postcondition": True, "recorded": ledger.own is not None}


def file_digest(data):
    return None if data is None else hashlib.sha256(data).hexdigest()


def settings_of(installed, current, enabled, active):
    """The declared settings of the time step and what this apply found, before its first change."""
    return {"chrony": ("package", installed), "chrony.conf": ("file", file_digest(current["data"])),
            "chronyd.enabled": ("unit", enabled), "chronyd.active": ("unit", active)}


def restore_of(current, enabled, active):
    return {
        "file": None if current["data"] is None else base64.b64encode(current["data"]).decode("ascii"),
        "mode": current["mode"], "uid": current["uid"], "gid": current["gid"],
        "label": None if current["label"] is None else current["label"].rstrip(b"\0").decode("utf-8", "replace"),
        "enabled": enabled, "active": active,
    }


def decoded_restore(restore):
    """The file bytes and label a record's restore holds; a restore this step did not write refuses before any change."""
    unreadable = Refused("time-record-unknown", "restore")
    if not isinstance(restore, dict) or set(restore) != RESTORE_KEYS:
        raise unreadable
    for key in ("mode", "uid", "gid"):
        if type(restore[key]) is not int or restore[key] < 0 or key == "mode" and restore[key] > 0o7777:  # pylint: disable=unidiomatic-typecheck
            raise unreadable
    if type(restore["enabled"]) is not bool or type(restore["active"]) is not bool:  # pylint: disable=unidiomatic-typecheck
        raise unreadable
    data, label = restore["file"], restore["label"]
    if data is not None:
        try:
            data = base64.b64decode(data, validate=True) if isinstance(data, str) else None
        except (binascii.Error, ValueError):
            data = None
        if data is None or len(data) > MAX_CONF:
            raise unreadable
    if label is not None:
        if not isinstance(label, str) or not label or len(label) > 4096 or "\0" in label:
            raise unreadable
        label = label.encode("utf-8") + b"\0"
    return data, label


def stamp_of(stamp):
    try:
        return provided_ledger.stamp_of(stamp.get("context"), stamp.get("ownership"), stamp.get("operation")) if isinstance(stamp, dict) else None
    except ValueError:
        return None


def execute(operation, digest, servers, stamp, block, rollback=False, destroy="", host=None):
    stamp = stamp_of(stamp)
    if operation not in OPERATIONS or not isinstance(digest, str) or not DIGEST.fullmatch(digest) or os.geteuid() != 0 or stamp is None:
        raise Refused("time-unavailable", "authority")
    keyed = isinstance(block, str) and provided_ledger.BLOCK.fullmatch(block) and isinstance(rollback, bool)
    if not valid_servers(servers) or not keyed:
        raise Refused("time-unavailable", "input")
    host = host if host is not None else Host()
    try:
        return run(host, operation, servers, digest, stamp, block, rollback, destroy)
    except provided_ledger.Refused as refused:
        raise Refused(refused.reason, refused.detail) from None


def run(host, operation, servers, digest, stamp, block, rollback, destroy):
    if operation in ("release", "inspect"):
        if (operation == "release") != bool(destroy):
            raise Refused("time-unavailable", "input")
        try:
            answer = provided_ledger.release("time", stamp, block, destroy, host.directory, host.lock_root, host.owner)
        except ValueError:
            raise Refused("time-unavailable", "input") from None
        return {"changed": False, "state": "released" if answer["released"] else "held" if answer["held"] else "absent", "postcondition": True,
                "settings": answer["settings"], "servers": list(servers)}
    result = host.observe(servers, stamp, block) if operation == "observe" else host.apply(servers, digest, stamp, block, rollback)
    return dict(result, servers=list(servers))
