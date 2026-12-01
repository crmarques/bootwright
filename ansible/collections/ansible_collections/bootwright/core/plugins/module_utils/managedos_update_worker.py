"""The fixed root worker that updates an installed machine within or to its release.

It runs on the installed machine as root, under the system's isolated Python,
and reads one JSON request on standard input: the operation, the installation
request's digest, the policy and the release. It proves that /etc/os-release
names that release, or under toRelease an earlier minor of its major, resolves
with the guest's own dnf what `dnf upgrade` would do, refusing a transaction
that moves redhat-release off the release and, from an earlier minor, one that
does not install the release's redhat-release, then runs `dnf
upgrade --refresh --assumeyes --comment=bootwright:<digest>`, only with at least
UPGRADE_FLOOR seconds of its session left; it never passes
--nogpgcheck, --allowerasing or --repofrompath and never changes a repository.

Under toLatest the release is a major, `9`. The worker proves that VERSION_ID
is a minor of it, takes as the target the highest redhat-release of that major
the repositories offer or the machine holds, never below VERSION_ID, refuses a
transaction that moves redhat-release to another version or leaves it behind
the target, and records the target. The release is then proved reached when
VERSION_ID is of the major and not below the target; the answer names the
release VERSION_ID realized.

The caller names the release pin the machine's later dnf runs keep: `release`
when the registration set the sticky release, `contentView` when a Satellite
that offers no such release had it unset, `variable` when nothing registers
and /etc/dnf/vars/releasever holds it. The record keeps it and an inspection
reports it.

Ownership is a root-only record, /etc/bootwright/update.json, keyed by the
request digest: `pending` before the upgrade, `upgraded` once dnf succeeded,
`complete` once the caller rebooted the machine and the release was proved
again. Under toLatest the record also carries the target as `release`. A
record of another digest is foreign and nothing is changed. The dnf history
transaction is the one carrying this request's comment, so a reply lost after
dnf ran is found by the next run rather than counted as nothing.

The answer is one line of JSON carrying closed reasons, states, counts and the
running kernel; a refusal's detail is only a version or a repository ID of a
closed character set. Only the standard library is imported at load; dnf is
imported when the guest needs it.
"""

from __future__ import annotations

import json
import os
import re
import stat
import subprocess
import sys
import time

RECORD_DIRECTORY = "/etc/bootwright"
RECORD = "/etc/bootwright/update.json"
OS_RELEASE = "/etc/os-release"
DNF = "/usr/bin/dnf"
SESSION_CEILING = 1740
UPGRADE_FLOOR = 900
MAX_INPUT = 4096
MAX_RECORD = 4096
MAX_OS_RELEASE = 65536
REASONS = ("update-release-mismatch", "update-release-drift", "update-release-unoffered", "update-no-repository",
           "update-foreign", "update-unavailable", "update-failed", "transport")
CAUSES = {"update-unavailable": ("metadata", "download", "timeout"),
          "update-failed": ("resolution", "transaction", "timeout", "history", "tooling")}
DETAILED = ("update-release-mismatch", "update-release-drift", "update-release-unoffered")
STATES = {"apply": ("pending", "upgraded", "complete"),
          "complete": ("complete",),
          "inspect": ("absent", "pending", "upgraded", "complete", "foreign")}
RECORD_STATES = ("pending", "upgraded", "complete")
KEYS = frozenset(("operation", "request", "policy", "release", "pin"))
PINS = ("release", "contentView", "variable", "major")
POLICIES = ("withinRelease", "toRelease", "toLatest")
DIGEST = re.compile(r"[0-9a-f]{64}")
RELEASE = re.compile(r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")
MAJOR = re.compile(r"(0|[1-9][0-9]*)")
TOKEN = re.compile(r"[A-Za-z0-9._+~-]{1,64}")
REPOSITORY = re.compile(r"[A-Za-z0-9._:-]{1,90}")
KERNEL = re.compile(r"[A-Za-z0-9._+~-]{1,128}")
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C"}
UNREADABLE = "unreadable"
COMMENT = "bootwright:"


class Refused(Exception):
    """A closed refusal; detail is a version or repository token of a closed character set, or empty."""

    def __init__(self, reason, cause=None, detail=""):
        super().__init__(reason)
        self.reason = reason
        self.cause = cause
        self.detail = detail


def read_bounded(descriptor, limit):
    """At most limit + 1 bytes from an open descriptor."""
    chunks = []
    size = 0
    while size <= limit:
        chunk = os.read(descriptor, limit + 1 - size)
        if not chunk:
            break
        chunks.append(chunk)
        size += len(chunk)
    return b"".join(chunks)


def token(value):
    """A version as a refusal may name it, or 'unknown'."""
    return value if isinstance(value, str) and TOKEN.fullmatch(value) else "unknown"


def version_id(path=OS_RELEASE):
    """VERSION_ID of os-release(5), unquoted, or ''."""
    try:
        descriptor = os.open(path, os.O_RDONLY | os.O_CLOEXEC | os.O_NONBLOCK)
    except OSError:
        return ""
    try:
        data = read_bounded(descriptor, MAX_OS_RELEASE)
    finally:
        os.close(descriptor)
    if len(data) > MAX_OS_RELEASE:
        return ""
    for line in data.decode("utf-8", "replace").splitlines():
        name, separator, value = line.strip().partition("=")
        if separator and name == "VERSION_ID":
            value = value.strip()
            if len(value) >= 2 and value[0] == value[-1] and value[0] in "\"'":
                value = value[1:-1]
            return value
    return ""


def load_dnf():
    """The system's dnf, imported only on the guest."""
    try:
        import dnf  # pylint: disable=import-outside-toplevel
        import dnf.exceptions  # pylint: disable=import-outside-toplevel
        import dnf.transaction  # pylint: disable=import-outside-toplevel
    except ImportError:
        raise Refused("update-failed", "tooling") from None
    return dnf


def forward(item, dnf):
    """Whether a history item installs a package rather than records one it replaced."""
    return getattr(item, "action", None) in getattr(dnf.transaction, "FORWARD_ACTIONS", ())


def pin_allowed(policy, pin):
    """Whether pin is one the policy's registration can leave: major under toLatest, any other else."""
    return pin == "major" if policy == "toLatest" else pin in PINS and pin != "major"


def numbers(version):
    return tuple(int(part) for part in version.split("."))


def of_major(version, major):
    """Whether version is a <major>.<minor> release of the major."""
    return RELEASE.fullmatch(version) is not None and numbers(version)[0] == int(major)


def reaches(found, major, target):
    """Whether found is a release of the major that is not below the target."""
    return of_major(found, major) and numbers(found) >= numbers(target)


def earlier_minor(found, release):
    """Whether found names an earlier minor of the release's major."""
    if not RELEASE.fullmatch(found) or not RELEASE.fullmatch(release):
        return False
    have, want = numbers(found), numbers(release)
    return have[0] == want[0] and have[1] < want[1]


def offered(install, release):
    return any(package.name == "redhat-release" and package.version == release for package in install)


def sources(dnf, base):
    """Read the guest's configuration and repositories, and fill the sack with fresh metadata."""
    base.conf.read()
    base.conf.substitutions.update_from_etc(base.conf.installroot)
    base.read_all_repos()
    enabled = list(base.repos.iter_enabled())
    if not enabled:
        raise Refused("update-no-repository")
    for repository in enabled:
        repository.metadata_expire = 0
    try:
        base.fill_sack(load_system_repo=True)
    except dnf.exceptions.Error:
        raise Refused("update-unavailable", "metadata") from None


def resolved(dnf, base):
    """The packages dnf upgrade would install."""
    base.upgrade_all()
    try:
        base.resolve()
    except dnf.exceptions.Error:
        raise Refused("update-failed", "resolution") from None
    return list(base.transaction.install_set)


def refuse_drift(install, release):
    for package in install:
        if package.name == "redhat-release" and package.version != release:
            repository = package.reponame if isinstance(package.reponame, str) and REPOSITORY.fullmatch(package.reponame) else "unknown"
            raise Refused("update-release-drift", detail=token(package.version) + "@" + repository)


def download(dnf, base, install):
    try:
        base.download_packages(install)
    except dnf.exceptions.Error:
        raise Refused("update-unavailable", "download") from None


def preview(release, found=None, dnf=None):
    """Resolve and download what dnf upgrade would do, applying nothing; the packages it would change.

    From an earlier minor, found, the transaction must install the release's redhat-release.
    """
    dnf = dnf or load_dnf()
    base = dnf.Base()
    try:
        sources(dnf, base)
        install = resolved(dnf, base)
        refuse_drift(install, release)
        if found is not None and found != release and not offered(install, release):
            raise Refused("update-release-unoffered", detail=token(found))
        download(dnf, base, install)
        return len(install)
    finally:
        base.close()


def newest_release(base, major, found):
    """The highest redhat-release of the major the sources offer or the machine holds, never below found."""
    versions = [package.version for package in base.sack.query().filter(name="redhat-release")
                if isinstance(package.version, str) and of_major(package.version, major)]
    return max(versions + [found], key=numbers)


def preview_latest(major, found, dnf=None):
    """Like preview, to the newest release of the major; (the packages it would change, that target).

    The transaction must install the target's redhat-release unless the machine is on it.
    """
    dnf = dnf or load_dnf()
    base = dnf.Base()
    try:
        sources(dnf, base)
        target = newest_release(base, major, found)
        install = resolved(dnf, base)
        refuse_drift(install, target)
        if target != found and not offered(install, target):
            raise Refused("update-failed", "resolution")
        download(dnf, base, install)
        return len(install), target
    finally:
        base.close()


def history(request, dnf=None):
    """(transaction ID, packages it installed) of the newest dnf history transaction carrying this request's comment, or (0, 0)."""
    dnf = dnf or load_dnf()
    base = dnf.Base()
    try:
        comment = COMMENT + request
        mine = [entry for entry in base.history.old() if getattr(entry, "comment", None) == comment]
        if not mine:
            return 0, 0
        entry = max(mine, key=lambda candidate: candidate.tid)
        return int(entry.tid), sum(1 for item in entry.packages() if forward(item, dnf))
    except Refused:
        raise
    except Exception:  # pylint: disable=broad-exception-caught
        raise Refused("update-failed", "history") from None
    finally:
        base.close()


def upgrade(request, timeout):
    """Run dnf upgrade once; its output is discarded and only its exit code is read."""
    argv = [DNF, "upgrade", "--refresh", "--assumeyes", "--comment=" + COMMENT + request]
    try:
        # A fixed argv on the guest; no AnsibleModule runs there.
        # pylint: disable-next=ansible-bad-function
        completed = subprocess.run(argv, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                   env=dict(ENVIRONMENT), cwd="/", timeout=timeout, check=False)
    except subprocess.TimeoutExpired:
        raise Refused("update-failed", "timeout") from None
    except FileNotFoundError:
        raise Refused("update-failed", "tooling") from None
    if completed.returncode != 0:
        raise Refused("update-failed", "transaction")


class Guest:
    """The installed machine's update state; every dependency is injectable."""

    def __init__(self, record=RECORD, directory=RECORD_DIRECTORY, owner=0, os_release=OS_RELEASE,
                 resolve=preview, resolve_latest=preview_latest, transactions=history, run=upgrade, kernel=None, clock=time.monotonic):
        self.record = record
        self.directory = directory
        self.owner = owner
        self.os_release = os_release
        self.resolve = resolve
        self.resolve_latest = resolve_latest
        self.transactions = transactions
        self.run = run
        self.kernel = kernel or (lambda: os.uname().release)
        self.clock = clock
        self.started = clock()

    def read_record(self):
        """The ownership record, None when absent, or UNREADABLE."""
        try:
            descriptor = os.open(self.record, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK)
        except FileNotFoundError:
            return None
        except OSError:
            return UNREADABLE
        try:
            status = os.fstat(descriptor)
            if (not stat.S_ISREG(status.st_mode) or status.st_uid != self.owner
                    or status.st_mode & 0o077 or status.st_size > MAX_RECORD):
                return UNREADABLE
            data = read_bounded(descriptor, MAX_RECORD)
        finally:
            os.close(descriptor)
        try:
            value = json.loads(data.decode("utf-8")) if len(data) <= MAX_RECORD else None
        except (ValueError, UnicodeError):
            return UNREADABLE
        keys = {"pin", "request", "state", "transaction"}
        if not isinstance(value, dict) or set(value) not in (keys, keys | {"release"}) or value["pin"] not in PINS:
            return UNREADABLE
        if "release" in value and (not isinstance(value["release"], str) or not RELEASE.fullmatch(value["release"])):
            return UNREADABLE
        if not isinstance(value["request"], str) or not DIGEST.fullmatch(value["request"]):
            return UNREADABLE
        transaction = value["transaction"]
        if value["state"] not in RECORD_STATES or type(transaction) is not int or transaction < 0:  # pylint: disable=unidiomatic-typecheck
            return UNREADABLE
        return value

    def owned(self, request, latest=False):
        """This request's record or None; any other record refuses update-foreign.

        Under toLatest a record names its target release; under any other policy it names none.
        """
        record = self.read_record()
        if record is None:
            return None
        if record == UNREADABLE or record["request"] != request or ("release" in record) != latest:
            raise Refused("update-foreign")
        return record

    def sync_directory(self):
        descriptor = os.open(self.directory, os.O_RDONLY | os.O_DIRECTORY | os.O_CLOEXEC)
        try:
            os.fsync(descriptor)
        finally:
            os.close(descriptor)

    def write(self, request, state, transaction, pin, release=None):
        """Publish the record atomically and durably as root-only canonical JSON; release is a toLatest record's target."""
        os.makedirs(self.directory, 0o700, exist_ok=True)
        content = {"pin": pin, "request": request, "state": state, "transaction": transaction}
        if release is not None:
            content["release"] = release
        data = json.dumps(content, sort_keys=True, separators=(",", ":")).encode("ascii")
        temporary = os.path.join(self.directory, ".update.json.tmp")
        descriptor = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_TRUNC | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600)
        try:
            os.fchmod(descriptor, 0o600)
            view = memoryview(data)
            while view:
                view = view[os.write(descriptor, view):]
            os.fsync(descriptor)
        finally:
            os.close(descriptor)
        os.replace(temporary, self.record)
        self.sync_directory()

    def prove_release(self, release, earlier=False):
        """VERSION_ID, which is the release, or with earlier an earlier minor of its major."""
        found = version_id(self.os_release)
        if found != release and not (earlier and earlier_minor(found, release)):
            raise Refused("update-release-mismatch", detail=token(found))
        return found

    def prove_latest(self, major, target=None):
        """VERSION_ID, which is a release of the major, and with a target not below it."""
        found = version_id(self.os_release)
        if not (reaches(found, major, target) if target is not None else of_major(found, major)):
            raise Refused("update-release-mismatch", detail=token(found))
        return found

    def remaining(self):
        return max(1, int(SESSION_CEILING - (self.clock() - self.started)))


def result(guest, changed, state, release, transaction, packages, pin=""):
    kernel = guest.kernel()
    return {"changed": changed, "kernel": kernel if isinstance(kernel, str) and KERNEL.fullmatch(kernel) else "unknown",
            "packages": packages, "pin": pin, "rebooted": state == "complete" and transaction != 0, "release": release,
            "state": state, "transaction": transaction}


def apply_operation(guest, payload):
    request, release, pin = payload["request"], payload["release"], payload["pin"]
    latest = payload["policy"] == "toLatest"
    record = guest.owned(request, latest)
    if latest:
        completed = record is not None and record["state"] == "complete"
        found = guest.prove_latest(release, record["release"] if completed else None)
    else:
        found = guest.prove_release(release, earlier=payload["policy"] == "toRelease")
    if record is not None and record["state"] != "pending":
        transaction = record["transaction"]
        if record["pin"] != pin:
            guest.write(request, record["state"], transaction, pin, record.get("release"))
        packages = guest.transactions(request)[1] if transaction else 0
        shown = found if latest and record["state"] == "complete" else record.get("release", release)
        return result(guest, record["state"] != "complete", record["state"], shown, transaction, packages, pin)
    if latest:
        counted, target = guest.resolve_latest(release, found)
    else:
        counted = guest.resolve(release) if found == release else guest.resolve(release, found)
        target = None
    if guest.remaining() < UPGRADE_FLOOR:
        raise Refused("update-unavailable", "timeout")
    guest.write(request, "pending", 0, pin, target)
    guest.run(request, guest.remaining())
    transaction, packages = guest.transactions(request)
    if counted and transaction == 0:
        raise Refused("update-failed", "history")
    guest.write(request, "upgraded", transaction, pin, target)
    return result(guest, True, "upgraded", target or release, transaction, packages, pin)


def complete_operation(guest, payload):
    request, release, pin = payload["request"], payload["release"], payload["pin"]
    latest = payload["policy"] == "toLatest"
    record = guest.owned(request, latest)
    if record is None or record["state"] == "pending":
        raise Refused("transport")
    if latest:
        shown = guest.prove_latest(release, record["release"])
    else:
        guest.prove_release(release)
        shown = release
    transaction = record["transaction"]
    packages = guest.transactions(request)[1] if transaction else 0
    if record["state"] != "complete" or record["pin"] != pin:
        guest.write(request, "complete", transaction, pin, record.get("release"))
    return result(guest, record["state"] != "complete", "complete", shown, transaction, packages, pin)


def inspect_operation(guest, payload):
    request, release = payload["request"], payload["release"]
    latest = payload["policy"] == "toLatest"
    try:
        record = guest.owned(request, latest)
    except Refused:
        return result(guest, False, "foreign", "", 0, 0)
    if record is None:
        return result(guest, False, "absent", "", 0, 0)
    state, transaction = record["state"], record["transaction"]
    found, packages = guest.transactions(request) if transaction else (0, 0)
    system = version_id(guest.os_release)
    reached = reaches(system, release, record["release"]) if latest else system == release
    if state == "complete" and (not reached or found != transaction):
        state = "upgraded"
    shown = (system if state == "complete" else record["release"]) if latest else release
    return result(guest, False, state, shown, transaction, packages, record["pin"])


OPERATIONS = {"apply": apply_operation, "complete": complete_operation, "inspect": inspect_operation}


def parse_request(data):
    """The validated request; every value is checked before any guest state is read."""
    if not isinstance(data, bytes) or len(data) > MAX_INPUT:
        raise Refused("transport")
    try:
        payload = json.loads(data.decode("utf-8"))
    except (ValueError, UnicodeError):
        raise Refused("transport") from None
    if not isinstance(payload, dict) or set(payload) != KEYS or payload["operation"] not in OPERATIONS:
        raise Refused("transport")
    if not isinstance(payload["request"], str) or not DIGEST.fullmatch(payload["request"]):
        raise Refused("transport")
    if payload["policy"] not in POLICIES:
        raise Refused("transport")
    if not isinstance(payload["release"], str) or not (MAJOR if payload["policy"] == "toLatest" else RELEASE).fullmatch(payload["release"]):
        raise Refused("transport")
    if payload["operation"] == "inspect":
        if payload["pin"] != "":
            raise Refused("transport")
    elif not pin_allowed(payload["policy"], payload["pin"]):
        raise Refused("transport")
    return payload


def answer(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":"))


def refusal(refused):
    reply = {"ok": False, "reason": refused.reason if refused.reason in REASONS else "transport"}
    if refused.cause is not None and refused.cause in CAUSES.get(reply["reason"], ()):
        reply["cause"] = refused.cause
    if reply["reason"] in DETAILED and refused.detail:
        reply["detail"] = refused.detail
    return reply


def main(stdin=None, stdout=None, guest=None):
    """Answer one request with exactly one line; never a traceback or any other output."""
    try:
        source = stdin if stdin is not None else sys.stdin.buffer
        payload = parse_request(source.read(MAX_INPUT + 1))
        reply = {"ok": True, "result": OPERATIONS[payload["operation"]](guest if guest is not None else Guest(), payload)}
    except Refused as refused:
        reply = refusal(refused)
    except BaseException:  # pylint: disable=broad-exception-caught
        reply = {"ok": False, "reason": "transport"}
    target = stdout if stdout is not None else sys.stdout
    target.write(answer(reply) + "\n")
    target.flush()
    return 0
