"""Set and prove the static and kernel hostname of one provided RHEL host."""

from __future__ import annotations

import os
import re

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process, host_lock, provided_ledger

HOSTNAMECTL = "/usr/bin/hostnamectl"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C"}
TIMEOUT = 30
MAX_OUTPUT = 4096
DIGEST = re.compile(r"[0-9a-f]{64}")
LABEL = re.compile(r"[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?")
OPERATIONS = ("apply", "observe", "release", "inspect")
STATES = ("absent", "complete", "released", "held")
REFUSALS = ("hostname-write", "hostname-unproved", "hostname-record-foreign", "hostname-record-busy", "hostname-record-unknown")


class Refused(Exception):
    """A closed refusal; the reason is one of REFUSALS."""

    def __init__(self, reason, detail=""):
        super().__init__(reason)
        self.reason = reason
        self.detail = detail


def valid_hostname(value):
    return (isinstance(value, str) and 0 < len(value) <= 253 and all(LABEL.fullmatch(label) for label in value.split(".")))


def hostnamectl(*arguments):
    """Run hostnamectl once, bounded; return its exit code and trimmed output."""
    try:
        code, output, _errors = bounded_process.run(
            [HOSTNAMECTL, *arguments], timeout=TIMEOUT, limit=MAX_OUTPUT, environment=ENVIRONMENT, cwd="/")
    except bounded_process.Failure:
        return None, ""
    return code, output.decode("utf-8", "replace").strip()


def current():
    """The kernel nodename and the static hostname, each as the host reports it."""
    code, static = hostnamectl("--static")
    if code != 0:
        raise Refused("hostname-unproved")
    return os.uname().nodename, static


def holds(hostname):
    return current() == (hostname, hostname)


def stamp_of(stamp):
    try:
        return provided_ledger.stamp_of(stamp.get("context"), stamp.get("ownership"), stamp.get("operation")) if isinstance(stamp, dict) else None
    except ValueError:
        return None


def recorded(stamp, block, directory, owner):
    """Whether this apply's record is on the host; one the observation cannot read counts as recorded."""
    try:
        return provided_ledger.read_own("hostname", stamp, block, directory, owner) is not None
    except provided_ledger.Refused:
        return True


def execute(operation, digest, hostname, stamp, block, rollback=False, destroy="", directory=provided_ledger.DIRECTORY,
            lock_root=host_lock.ROOT, owner=0):
    stamp = stamp_of(stamp)
    keyed = isinstance(block, str) and provided_ledger.BLOCK.fullmatch(block) and isinstance(rollback, bool) and isinstance(destroy, str)
    if (operation not in OPERATIONS or not isinstance(digest, str) or not DIGEST.fullmatch(digest)
            or not valid_hostname(hostname) or os.geteuid() != 0 or stamp is None or not keyed):
        raise Refused("hostname-write")
    try:
        if operation in ("release", "inspect"):
            if (operation == "release") != bool(destroy):
                raise Refused("hostname-write")
            try:
                answer = provided_ledger.release("hostname", stamp, block, destroy, directory, lock_root, owner)
            except ValueError:
                raise Refused("hostname-write") from None
            state = "released" if answer["released"] else "held" if answer["held"] else "absent"
            return {"changed": False, "state": state, "hostname": hostname, "settings": answer["settings"]}
        if operation == "observe":
            return {"changed": False, "state": "complete" if holds(hostname) else "absent", "hostname": hostname,
                    "recorded": recorded(stamp, block, directory, owner)}
        with provided_ledger.Ledger("hostname", stamp, block, digest, rollback, directory, lock_root, owner) as ledger:
            return converge(ledger, hostname)
    except provided_ledger.Refused as refused:
        raise Refused(refused.reason, refused.detail) from None


def converge(ledger, hostname):
    """Record the names found before the first change, set the name, prove it and settle the record."""
    node, static = current()
    own = ledger.own
    changed = (node, static) != (hostname, hostname)
    if own is None and (changed or ledger.foreign):
        ledger.begin({"kernel-hostname": ("setting", provided_ledger.found_text(node)),
                      "static-hostname": ("setting", provided_ledger.found_text(static))}, {})
    if changed:
        if own is not None and own["state"] == "applied":
            ledger.amend(pending=True)
        code, _output = hostnamectl("set-hostname", hostname)
        if code != 0:
            raise Refused("hostname-write")
        if not holds(hostname):
            raise Refused("hostname-unproved")
    if ledger.own is not None and ledger.own["state"] == "pending":
        ledger.settle({"kernel-hostname": hostname, "static-hostname": hostname})
    return {"changed": changed, "state": "complete", "hostname": hostname, "recorded": ledger.own is not None}
