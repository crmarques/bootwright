"""Reconcile one owner's release-bounded update on a provided RHEL host.

Under toLatest the release is a major. The host may run any minor of it; the
update moves it to the newest redhat-release of the major its sack offers, a
target the receipt records before the transaction, and a later proof accepts a
VERSION_ID of the major not below it. A Subscription Manager pin then means no
sticky release: it is cleared and proved unset. Without the pin a held release,
a releasever variable other than the major or a hosted-DVD release policy left
on the host refuses before any change, and none of them is ever modified.
"""

from __future__ import annotations

import contextlib
import fcntl
import json
import os
import re
import secrets
import stat

from ansible_collections.bootwright.core.plugins.module_utils import host_lock, provided_ledger
from ansible_collections.bootwright.core.plugins.module_utils import managedos_release_index as release_index
from ansible_collections.bootwright.core.plugins.module_utils import managedos_update_worker as shared
from ansible_collections.bootwright.core.plugins.module_utils import managedos_rhsm_worker as rhsm
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical

ROOT, DIRECTORY = os.path.split("/etc/bootwright/provided-updates")
BOOT_ID = "/proc/sys/kernel/random/boot_id"
FIPS = "/proc/sys/crypto/fips_enabled"
BOOT = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}")
RELEASE_TAG = re.compile(r"(?:^|[.+])el([0-9]+)(?:[_.]([0-9]+))?(?:$|[.+_])")
RELEASE_PREFERENCE = re.compile(rb"Release: ([A-Za-z0-9._-]{1,64})")
# The outer subscription-manager CLI can enable disabled DNF plugins and
# change certificate permissions. Dispatch just its native release command.
RHSM_RELEASE = """\
import sys
from subscription_manager.i18n import configure_i18n
configure_i18n()
from subscription_manager.injectioninit import init_dep_injection
init_dep_injection()
from subscription_manager.cli_command.release import ReleaseCommand
sys.exit(ReleaseCommand().main([sys.argv[1]]))
"""
COMMENT = "bootwright-provided-update:"
STATES = ("absent", "pending", "upgraded", "complete", "released", "held")
POLICIES = ("withinRelease", "toRelease", "toLatest")
RELEASEVER = "/etc/dnf/vars/releasever"
UNSET = "unset"
IDENTITY = ("redhat-release", "redhat-release-eula")
REFUSALS = (
    "update-release-mismatch", "update-release-unavailable", "update-release-drift", "update-no-repository",
    "update-repository-missing", "update-repository-drift",
    "update-pin-unavailable", "update-pin-unproved", "update-package-index", "update-package-policy",
    "update-foreign", "update-unavailable", "update-failed", "update-reboot",
    "update-record-foreign", "update-record-busy", "update-record-unknown",
)
DIRECTORY_FLAGS = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC


def read_value(path, pattern, limit, reason):
    with open(path, "rb") as stream:
        value = stream.read(limit + 1).strip().decode("ascii", "replace")
    if not pattern.fullmatch(value):
        raise shared.Refused(reason)
    return value


def earlier_minor(found, release):
    if not shared.RELEASE.fullmatch(found):
        return False
    have, want = (tuple(int(part) for part in value.split(".")) for value in (found, release))
    return have[0] == want[0] and have[1] < want[1]


def read_os_release(path):
    """(ID, VERSION_ID) of os-release(5), unquoted."""
    with open(path, "rb") as stream:
        data = stream.read(shared.MAX_OS_RELEASE + 1)
    if len(data) > shared.MAX_OS_RELEASE:
        raise shared.Refused("update-release-mismatch", detail="unknown")
    values = dict(line.split("=", 1) for line in data.decode("utf-8", "replace").splitlines()
                  if line.startswith(("ID=", "VERSION_ID=")))
    return values.get("ID", "").strip().strip("\"'"), values.get("VERSION_ID", "").strip().strip("\"'")


def prove_release(release, path=shared.OS_RELEASE, earlier=False):
    """Require RHEL at the release, or before a move to it an earlier minor of its major; return VERSION_ID."""
    identity, found = read_os_release(path)
    if identity != "rhel" or found != release and not (earlier and earlier_minor(found, release)):
        raise shared.Refused("update-release-mismatch", detail=shared.token(found))
    return found


def prove_major(major, target=None, path=shared.OS_RELEASE):
    """Require RHEL at a minor of the major, with a target not below it; return VERSION_ID."""
    identity, found = read_os_release(path)
    if identity != "rhel" or not (shared.reaches(found, major, target) if target is not None else shared.of_major(found, major)):
        raise shared.Refused("update-release-mismatch", detail=shared.token(found))
    return found


def boot_id():
    return read_value(BOOT_ID, BOOT, 64, "update-reboot")


def fips_mode():
    return read_value(FIPS, re.compile("[01]"), 4, "update-failed")


def release_command(option):
    return ["/usr/bin/python3", "-I", "-c", RHSM_RELEASE, option]


def read_rhsm_release(option):
    """Read a fixed Subscription Manager command with a bounded, C-locale answer."""
    try:
        answer = rhsm.bounded_capture(release_command(option), rhsm.RELEASE_CEILING)
    except (rhsm.Refused, OSError):
        raise shared.Refused("update-pin-unproved", "tooling") from None
    if answer is None:
        raise shared.Refused("update-pin-unproved", "timeout")
    if answer[0] != 0 or len(answer[1]) > rhsm.MAX_RELEASES:
        raise shared.Refused("update-pin-unproved", "query")
    return answer[1]


def read_pin():
    answer = read_rhsm_release("--show").strip()
    if answer == b"Release not set":
        return ""
    pinned = RELEASE_PREFERENCE.fullmatch(answer)
    if not pinned:
        raise shared.Refused("update-pin-unproved", "read-back")
    return pinned[1].decode("ascii")


def prove_pin(release):
    if read_pin() != release:
        raise shared.Refused("update-pin-unproved", "read-back")


def run_release(option):
    try:
        code = rhsm.bounded_run(release_command(option), rhsm.RELEASE_CEILING)
    except (rhsm.Refused, OSError):
        raise shared.Refused("update-pin-unproved", "tooling") from None
    if code is None:
        raise shared.Refused("update-pin-unproved", "timeout")
    if code != 0:
        raise shared.Refused("update-pin-unproved", "set")


def converge_pin(release, before_set, unfinished=False):
    """Repeat an interrupted setter to finish its local repo/cache updates as well."""
    if release not in rhsm.offered(read_rhsm_release("--list")):
        raise shared.Refused("update-pin-unavailable")
    if read_pin() == release and not unfinished:
        return
    before_set()
    run_release("--set=" + release)
    prove_pin(release)


def prove_unset():
    if read_pin():
        raise shared.Refused("update-pin-unproved", "read-back")


def converge_unset(before_unset, unfinished=False):
    """Clear the sticky release; repeat an interrupted clearing to finish its local repo/cache updates as well."""
    if not read_pin() and not unfinished:
        return
    before_unset()
    run_release("--unset")
    prove_unset()


def read_lock():
    """The sticky release the host holds, or '' when it is unregistered or has no Subscription Manager to hold one."""
    if not (os.path.exists(rhsm.CONSUMER_CERT) and os.path.exists(rhsm.SUBSCRIPTION_MANAGER)):
        return ""
    return read_pin()


def prove_releasever(major, path=RELEASEVER):
    """A DNF releasever variable other than the major bounds the packages to a minor; it is never changed."""
    try:
        descriptor = os.open(path, os.O_RDONLY | os.O_NONBLOCK | os.O_CLOEXEC)
    except FileNotFoundError:
        return
    except OSError:
        raise shared.Refused("update-pin-unproved", "releasever") from None
    try:
        data = shared.read_bounded(descriptor, 64) if stat.S_ISREG(os.fstat(descriptor).st_mode) else None
    except OSError:
        data = None
    finally:
        os.close(descriptor)
    if data is None or data.strip().decode("ascii", "replace") != major:
        raise shared.Refused("update-pin-unproved", "releasever")


def releasever_paths(dnf):
    """Every releasever variable file DNF reads: /etc/dnf/vars and each configured variable directory."""
    with dnf.Base() as base:
        base.conf.read()
        directories = list(base.conf.varsdir)
    return sorted({RELEASEVER, *(os.path.join(directory, "releasever") for directory in directories)})


def release_policy_present(dnf):
    """Whether a hosted-DVD release policy plugin or its list stands in any plugin directory DNF reads."""
    names = (release_index.PLUGIN, release_index.plugin.LIST)
    with dnf.Base() as base:
        base.conf.read()
        directories = {dnf.const.PLUGINPATH, *base.conf.pluginpath}
    return any(os.path.lexists(os.path.join(directory, name)) for directory in directories for name in names)


def recorded_policy(ledger):
    """Whether the ledger names a present release policy as Bootwright's own: a released apply left it, or this block found it so.

    Only then does a toLatest apply remove it; any other present policy bounds the packages to one minor and refuses."""
    if ledger is None:
        return False
    records = [entry[1] for entry in ledger.history] + ([ledger.own] if ledger.own is not None else [])
    for record in records:
        for item in record["settings"]:
            if item["key"] == "dnf-release-policy" and (item["current"] if record["state"] == "released" else item["found"]) == "present":
                return True
    return False


def found_lock():
    """The sticky release before the first change, recorded as found; a host that does not answer records unknown."""
    try:
        return read_lock()
    except shared.Refused:
        return "unknown"


def sync_parent(path, parent):
    if parent is not None:
        os.fsync(parent)
        return
    descriptor = os.open(os.path.dirname(path), DIRECTORY_FLAGS)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def safe_directory(path, *, parent=None, create=False, mode=0o700):
    created = False
    if create:
        with contextlib.suppress(FileExistsError):
            os.mkdir(path, mode, dir_fd=parent)
            created = True
        # Another apply may just have created the same entry. Synchronize
        # either way before a transaction can depend on the directory.
        sync_parent(path, parent)
    descriptor = os.open(path, DIRECTORY_FLAGS, dir_fd=parent)
    if created:
        os.fchmod(descriptor, mode)
    info = os.fstat(descriptor)
    if info.st_uid != 0 or info.st_mode & (0o022 if parent is None else 0o077):
        os.close(descriptor)
        raise shared.Refused("update-foreign")
    return descriptor


@contextlib.contextmanager
def directory(root, apply):
    """All owners on a host hold one lock while reading or changing receipts and DNF."""
    with contextlib.ExitStack() as stack:
        try:
            parent = safe_directory(root, create=apply)
            stack.callback(os.close, parent)
            descriptor = safe_directory(DIRECTORY, parent=parent, create=apply)
            stack.callback(os.close, descriptor)
        except FileNotFoundError:
            if apply:
                raise
            yield None
            return
        except OSError:
            raise shared.Refused("update-foreign") from None
        try:
            fcntl.flock(descriptor, (fcntl.LOCK_EX if apply else fcntl.LOCK_SH) | fcntl.LOCK_NB)
        except BlockingIOError:
            raise shared.Refused("update-unavailable", "busy") from None
        yield descriptor


def valid_pin_record(value, major=None):
    if "pin" not in value:
        return "index" not in value
    pin = value["pin"]
    if pin == "setting":
        return value["state"] == "pending" and "index" not in value
    if major is not None:
        return pin == UNSET and "index" not in value
    return (isinstance(pin, str) and len(pin) <= 64 and bool(shared.RELEASE.fullmatch(pin))
            and ("index" not in value or isinstance(value["index"], str) and bool(shared.DIGEST.fullmatch(value["index"]))))


def valid_target(value, major):
    """Under toLatest a record names the release its transaction moves to, from the transaction on; otherwise none."""
    if major is None:
        return "target" not in value
    if "target" not in value:
        return value["state"] == "pending"
    return isinstance(value["target"], str) and len(value["target"]) <= 64 and shared.of_major(value["target"], major)


def valid_receipt(value, digest, major=None):
    """A receipt of this request; major is the declared major of a toLatest request, whose receipt may carry a target."""
    return (isinstance(value, dict) and set(value) - {"pin", "index", "target"} == {"request", "boot", "fips", "state", "packages", "transaction"}
            and value["request"] == digest and isinstance(value["boot"], str) and bool(BOOT.fullmatch(value["boot"]))
            and value["fips"] in ("0", "1") and value["state"] in STATES[1:4]
            and valid_pin_record(value, major) and valid_target(value, major)
            and all(type(value[key]) is int and 0 <= value[key] <= 2147483647  # pylint: disable=unidiomatic-typecheck
                    for key in ("packages", "transaction"))
            and bool(value["packages"]) == bool(value["transaction"])
            and (value["state"] != "pending" or value["transaction"] == 0)
            and (value["state"] != "upgraded" or value["transaction"] > 0))


class Receipt:
    """A root-only receipt belonging to one original apply, beneath an opened directory."""

    def __init__(self, descriptor, owner, digest, major=None):
        self.descriptor = descriptor
        self.name = owner + ".json"
        self.digest = digest
        self.major = major

    def read(self):
        if self.descriptor is None:
            return None
        try:
            descriptor = os.open(self.name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC, dir_fd=self.descriptor)
        except FileNotFoundError:
            return None
        except OSError:
            raise shared.Refused("update-foreign") from None
        try:
            info = os.fstat(descriptor)
            if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_nlink != 1 or info.st_mode & 0o077:
                raise shared.Refused("update-foreign")
            data = shared.read_bounded(descriptor, shared.MAX_RECORD)
            value = json.loads(data) if len(data) <= shared.MAX_RECORD else None
        except (ValueError, UnicodeError, OSError):
            raise shared.Refused("update-foreign") from None
        finally:
            os.close(descriptor)
        if not valid_receipt(value, self.digest, self.major):
            raise shared.Refused("update-foreign")
        return value

    def write(self, record):
        temporary = "." + secrets.token_hex(16)
        descriptor = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_CLOEXEC, 0o600, dir_fd=self.descriptor)
        try:
            with os.fdopen(descriptor, "wb") as stream:
                stream.write(canonical(record))
                stream.flush()
                os.fsync(stream.fileno())
            os.replace(temporary, self.name, src_dir_fd=self.descriptor, dst_dir_fd=self.descriptor)
            os.fsync(self.descriptor)
        finally:
            with contextlib.suppress(FileNotFoundError):
                os.unlink(temporary, dir_fd=self.descriptor)


def history(owner, dnf):
    """Only DNF's completed transaction is recovery evidence."""
    try:
        with dnf.Base() as base:
            base.conf.read()
            entries = [entry for entry in base.history.old() if entry.comment == COMMENT + owner]
            if not entries:
                return 0, 0
            if len(entries) != 1 or entries[0].return_code != 0:
                raise shared.Refused("update-failed", "history")
            entry = entries[0]
            count = sum(1 for item in entry.packages() if item.is_package() and shared.forward(item, dnf))
            if entry.tid <= 0 or count <= 0:
                raise shared.Refused("update-failed", "history")
            return entry.tid, count
    except shared.Refused:
        raise
    except Exception:  # pylint: disable=broad-exception-caught
        raise shared.Refused("update-failed", "history") from None


def repository_token(value):
    return value if isinstance(value, str) and shared.REPOSITORY.fullmatch(value) else "unknown"


def release_swap(package, version):
    repository = repository_token(getattr(package, "reponame", ""))
    raise shared.Refused("update-release-drift", detail=shared.token(version) + "@" + repository)


def check_release_transaction(transaction, release, installed, latest=False):
    """Reject an identity change other than one to the release, and a visible later RHEL content tag.

    A host on an earlier minor moves only when the transaction installs the release's own identity;
    under toLatest the release is the target, and a transaction that does not reach it is no resolution.
    """
    installing = list(transaction.install_set)
    target = tuple(int(part) for part in release.split("."))
    for package in installing:
        if package.name in IDENTITY and package.version != release:
            release_swap(package, package.version)
        tag = RELEASE_TAG.search(package.release)
        if tag and (int(tag[1]) != target[0] or tag[2] is not None and int(tag[2]) > target[1]):
            release_swap(package, ".".join(part for part in tag.groups() if part is not None))
    replacements = {package.name for package in installing if package.version == release}
    for package in transaction.remove_set:
        if package.name in IDENTITY and package.name not in replacements:
            release_swap(package, "removed")
    if installed != release and "redhat-release" not in replacements:
        if latest:
            raise shared.Refused("update-failed", "resolution")
        raise shared.Refused("update-release-unavailable", detail=shared.token(installed))
    return installing


def configure(base, owner, repositories=(), tree=None):
    """Read host DNF configuration and select only the requested repositories, and a pinned DVD's, for this solve."""
    base.conf.read()
    base.conf.substitutions.update_from_etc(base.conf.installroot, varsdir=base.conf.varsdir)
    base.conf.history_record = True
    base.conf.comment = COMMENT + owner
    base.conf.exit_on_lock = True
    base.conf.assumeno = True
    base.init_plugins()
    base.pre_configure_plugins()
    base.read_all_repos()
    base.configure_plugins()
    if repositories:
        for repository_id in repositories:
            if repository_id not in base.repos:
                raise shared.Refused("update-repository-missing", detail=repository_id)
    selected = set(repositories) | set(tree.repositories(base) if tree else ())
    if repositories:
        for repository_id, repo in base.repos.items():
            if repository_id in selected:
                repo.enable()
            else:
                repo.disable()
    enabled = list(base.repos.iter_enabled())
    if not enabled:
        raise shared.Refused("update-no-repository")
    for repo in enabled:
        repo.metadata_expire = 0
        repo.skip_if_unavailable = False


def unreadable_repository(base, dnf):
    """After a failed metadata load, name the first enabled repository that still cannot be read."""
    for repo in base.repos.iter_enabled():
        try:
            repo.load()
        except dnf.exceptions.Error:
            return "metadata@" + repository_token(repo.id)
    return "metadata"


def check_signatures(base, packages):
    # Match DNF's convention: the active RPM policy can require package
    # signatures even when a repository's own option is disabled.
    import rpm  # pylint: disable=import-outside-toplevel

    if rpm.expandMacro("%_pkgverify_level") in ("signature", "all"):
        for repo in base.repos.iter_enabled():
            repo.gpgcheck = True
    for package in packages:
        if base.package_signature_check(package)[0] != 0:
            raise shared.Refused("update-failed", "signature")


def load_sack(base, dnf, tree):
    try:
        base.fill_sack(load_system_repo=True)
    except dnf.exceptions.Error as error:
        if tree and not isinstance(error, dnf.exceptions.RepoError):
            raise shared.Refused("update-package-policy", "not-loaded") from None
        detail = unreadable_repository(base, dnf)
        reason = "update-package-index" if detail.startswith("metadata@bootwright-tree-") else "update-unavailable"
        raise shared.Refused(reason, "metadata", detail=detail) from None


def check_sources(packages, selected):
    if selected is None:
        return
    for package in packages:
        source = getattr(package, "reponame", "")
        if source not in selected:
            raise shared.Refused("update-repository-drift", detail=repository_token(source))


class Latest:
    """A toLatest transaction's target: the recorded one on a resume, else the newest release of the major the sack holds."""

    def __init__(self, major, recorded, keep):
        self.major = major
        self.target = recorded
        self.keep = keep

    def settle(self, base, installed):
        if self.target is None:
            self.target = shared.newest_release(base, self.major, installed)
        return self.target


def upgrade(owner, release, installed, dnf, repositories=(), pin=False, tree=None, latest=None):
    """Commit the inspected solver result once; do not let a second solve select different RPMs.

    A package-tree pin is (PackageTree, list digest): the solve runs under the published plugin it proves loaded.
    Under toLatest the release is the major: the target is settled from the filled sack, as the transaction's
    release, and kept in the receipt before the transaction.
    """
    from dnf.callback import TransactionProgress  # pylint: disable=import-outside-toplevel

    class Progress(TransactionProgress):
        failed = False

        def error(self, message):
            del message
            self.failed = True

    policy, digest = tree or (None, None)
    with dnf.Base() as base:
        configure(base, owner, repositories, policy)
        selected = set(repositories) | set(release_index.TREE_IDS if policy else ()) if repositories else None
        load_sack(base, dnf, policy)
        if latest:
            release = latest.settle(base, installed)
        if policy:
            policy.prove_loaded(base, digest)
            base.conf.best = True
        base.upgrade_all()
        try:
            base.resolve()
        except dnf.exceptions.Error:
            raise shared.Refused("update-failed", "resolution") from None
        packages = check_release_transaction(base.transaction, release, installed, latest is not None)
        check_sources(packages, selected)
        if not packages:
            return False
        try:
            base.download_packages(packages)
        except dnf.exceptions.Error:
            raise shared.Refused("update-unavailable", "download") from None
        check_signatures(base, packages)
        prove_release(installed)
        if pin and latest:
            prove_unset()
        elif pin:
            prove_pin(release)
        if policy:
            policy.prove(dnf, digest)
        if latest:
            latest.keep(release)
        progress = Progress()
        base.do_transaction(progress)
        if progress.failed:
            raise shared.Refused("update-failed", "transaction")
    return True


def result(record, changed=False, pin="", found=None):
    """The answer; under toLatest found is the realized VERSION_ID, and a record past its pending state names its target."""
    answer = {"changed": changed, "state": record["state"] if record else "absent",
              "packages": record["packages"] if record else 0,
              "transaction": record["transaction"] if record else 0,
              "rebooted": bool(record and record["state"] == "complete" and record["transaction"])}
    if pin:
        answer["pinnedRelease"] = pin
    if found is not None:
        answer["release"] = found
        if record and record["state"] != "pending":
            answer["target"] = record["target"]
    return answer


class Update:
    """Coordinate the receipt, exact transaction and boot proof."""

    def __init__(self, receipt, owner, release, policy, repositories=(), pin=False, dnf=shared.load_dnf, tree=None,
                 hawkey=None, ledger=None):
        self.receipt = receipt
        self.ledger = ledger
        self.owner = owner
        self.release = release
        self.policy = policy
        self.latest = policy == "toLatest"
        self.repositories = repositories
        self.pin = pin
        self.tree = tree
        self.dnf = dnf
        self.hawkey = hawkey or load_hawkey

    def starting_release(self):
        """Before its transaction a move to the release also admits an earlier minor; toLatest admits any minor of the major."""
        if self.latest:
            return prove_major(self.release)
        return prove_release(self.release, earlier=self.policy == "toRelease")

    def proved_release(self, record):
        """After the transaction the release, or under toLatest a minor of the major not below the record's target."""
        if self.latest:
            return prove_major(self.release, record["target"])
        return prove_release(self.release)

    def admit_latest(self):
        """Before any change, refuse what bounds the packages to a minor: a DVD policy, a releasever file or a release lock.

        A release policy an earlier Bootwright apply left, as the ledger records it, is removed after this block's record."""
        present = release_policy_present(self.dnf())
        if present and not recorded_policy(self.ledger):
            raise shared.Refused("update-package-policy", "present")
        for path in releasever_paths(self.dnf()):
            prove_releasever(self.release, path)
        if not self.pin and read_lock() not in ("", self.release):
            raise shared.Refused("update-pin-unproved", "locked")
        if present:
            self.begin()
            release_index.withdraw(self.dnf())

    def begin(self):
        """Write the block's ledger record before its first change: the release lock and the release policy it found."""
        if self.ledger is not None and self.ledger.own is None:
            policy = "present" if release_policy_present(self.dnf()) else None
            self.ledger.begin({"release-lock": ("setting", found_lock()), "dnf-release-policy": ("file", policy)}, {})

    def settle(self):
        if self.ledger is not None and self.ledger.own is not None and self.ledger.own["state"] == "pending":
            policy = "present" if release_policy_present(self.dnf()) else None
            self.ledger.settle({"release-lock": found_lock(), "dnf-release-policy": policy})

    def finish(self, record, changed):
        found = self.proved_release(record)
        pin = self.prove_recorded_pin(record)
        if fips_mode() != record["fips"]:
            raise shared.Refused("update-reboot", "fips")
        self.prove_transaction(record)
        if record["state"] == "upgraded" and boot_id() != record["boot"]:
            record = dict(record, state="complete")
            self.receipt.write(record)
        if record["state"] == "complete":
            self.settle()
        return result(record, changed, pin, found if self.latest else None)

    def prove_recorded_pin(self, record):
        if self.latest:
            return self.prove_recorded_unset(record)
        want = self.release if self.pin or self.tree else ""
        if record.get("pin", "") != want or ("index" in record) != bool(self.tree):
            raise shared.Refused("update-pin-unproved", "receipt")
        if self.tree:
            self.tree.prove(self.dnf(), record["index"])
        elif self.pin:
            prove_pin(want)
        return want

    def prove_recorded_unset(self, record):
        """Under toLatest a pin is the cleared release lock, which is proved and never published as a release."""
        if record.get("pin", "") != (UNSET if self.pin else "") or "index" in record:
            raise shared.Refused("update-pin-unproved", "receipt")
        if self.pin:
            prove_unset()
        return ""

    def prepare_pin(self, record):
        if self.tree:
            record = dict(record, pin=self.release, index=self.tree.prepare(self.dnf(), self.hawkey()))
        elif self.pin and self.latest:
            converge_unset(lambda: self.receipt.write(dict(record, pin="setting")), unfinished=record.get("pin") == "setting")
            record = dict(record, pin=UNSET)
        elif self.pin:
            converge_pin(self.release, lambda: self.receipt.write(dict(record, pin="setting")),
                         unfinished=record.get("pin") == "setting")
            record = dict(record, pin=self.release)
        else:
            return record
        self.receipt.write(record)
        return record

    def observed_pin(self, record):
        """A pending receipt reports a pin only while the host still proves it; apply repeats an unproved one."""
        if self.latest or record.get("pin") != self.release:
            return ""
        if self.tree:
            try:
                self.tree.prove(self.dnf(), record.get("index", ""))
            except shared.Refused:
                return ""
            return self.release
        return self.release if self.pin and read_pin() == self.release else ""

    def transact(self, record, installed, dnf):
        """Run the transaction once; (the record, with a toLatest target, whether packages changed)."""
        tree = ((self.tree, record["index"]),) if self.tree else ()
        if not self.latest:
            return record, upgrade(self.owner, self.release, installed, dnf, self.repositories, self.pin, *tree)
        goal = Latest(self.release, record.get("target"), lambda target: self.receipt.write(dict(record, target=target)))
        ran = upgrade(self.owner, self.release, installed, dnf, self.repositories, self.pin, latest=goal)
        return dict(record, target=goal.target), ran

    def apply(self, record):
        if record is not None and record["state"] != "pending":
            return self.finish(record, record["state"] == "upgraded")
        installed = self.starting_release()
        if self.latest:
            self.admit_latest()
        self.begin()
        if record is None:
            record = {"request": self.receipt.digest, "state": "pending", "boot": boot_id(),
                      "fips": fips_mode(), "transaction": 0, "packages": 0}
            self.receipt.write(record)
        if fips_mode() != record["fips"]:
            raise shared.Refused("update-reboot", "fips")
        dnf = self.dnf()
        transaction, packages = history(self.owner, dnf)
        if not transaction:
            record = self.prepare_pin(record)
            record = dict(record, boot=boot_id())
            self.receipt.write(record)
            record, ran = self.transact(record, installed, dnf)
            if ran:
                transaction, packages = history(self.owner, dnf)
                if not transaction:
                    raise shared.Refused("update-failed", "history")
        if self.latest and "target" not in record:
            raise shared.Refused("update-failed", "history")
        self.prove_recorded_pin(record)
        record = dict(record, state="upgraded" if transaction else "complete", transaction=transaction, packages=packages)
        self.receipt.write(record)
        return self.finish(record, True)

    def prove_transaction(self, record):
        if record["transaction"] and history(self.owner, self.dnf()) != (record["transaction"], record["packages"]):
            raise shared.Refused("update-failed", "history")

    def observe(self, record):
        if record is None:
            return result(None, found=prove_major(self.release) if self.latest else None)
        if record["state"] == "pending":
            found = self.starting_release()
            pin = self.observed_pin(record)
        else:
            found = self.proved_release(record)
            pin = self.prove_recorded_pin(record)
        if record["state"] == "complete" and (fips_mode() != record["fips"] or record["transaction"] and boot_id() == record["boot"]):
            raise shared.Refused("update-reboot", "boot-proof")
        return result(record, pin=pin, found=found if self.latest else None)


def load_hawkey():
    try:
        import hawkey  # pylint: disable=import-outside-toplevel,import-error
    except ImportError:
        raise shared.Refused("update-failed", "tooling") from None
    return hawkey


def tree_pin(pin, release, certificate):
    """The package-tree arm of the frozen pin, or None for the Subscription Manager arm or no pin."""
    if pin is None or pin == {"subscriptionManager": {}}:
        return None
    if not isinstance(pin, dict) or set(pin) != {"packageTree"} or not release_index.valid_tree(pin["packageTree"]):
        raise shared.Refused("update-failed", "authority")
    return release_index.PackageTree(pin["packageTree"], release, certificate)


@contextlib.contextmanager
def tree_certificate(root, descriptor, owner, bundle):
    """The DVD server's CA, root-only beside the receipts for this apply alone, as the transient repositories' only trust."""
    if bundle is None:
        yield None
        return
    try:
        data = rhsm.ca_bundle(bundle)
    except Exception:  # pylint: disable=broad-exception-caught
        raise shared.Refused("update-package-index", "certificate") from None
    name = owner + ".tree-ca.pem"
    with contextlib.suppress(FileNotFoundError):
        os.unlink(name, dir_fd=descriptor)
    fd = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600, dir_fd=descriptor)
    try:
        with os.fdopen(fd, "wb") as stream:
            stream.write(data)
        yield os.path.join(root, DIRECTORY, name)
    finally:
        with contextlib.suppress(FileNotFoundError):
            os.unlink(name, dir_fd=descriptor)


def valid_request(operation, owner, digest, release, policy, repositories):
    return (operation in ("apply", "complete", "observe") and policy in POLICIES
            and all(isinstance(value, str) and shared.DIGEST.fullmatch(value) for value in (owner, digest))
            and isinstance(release, str) and len(release) <= 64
            and (shared.MAJOR if policy == "toLatest" else shared.RELEASE).fullmatch(release)
            and isinstance(repositories, (list, tuple))
            and all(isinstance(repo, str) and shared.REPOSITORY.fullmatch(repo) for repo in repositories)
            and len(set(repositories)) == len(repositories) and os.geteuid() == 0)


def stamp_of(stamp):
    try:
        return provided_ledger.stamp_of(stamp.get("context"), stamp.get("ownership"), stamp.get("operation")) if isinstance(stamp, dict) else None
    except ValueError:
        return None


@contextlib.contextmanager
def ledger_of(operation, stamp, block, digest, rollback, ledger_directory, lock_root, owner):
    """The update family's ledger for an apply or its completion, held for the whole step; an observation takes none."""
    if operation == "observe":
        yield None
        return
    try:
        with provided_ledger.Ledger("update", stamp, block, digest, rollback, ledger_directory, lock_root, owner) as ledger:
            yield ledger
    except provided_ledger.Refused as refused:
        raise shared.Refused(refused.reason, detail=refused.detail) from None


def release_record(stamp, block, destroy, ledger_directory=provided_ledger.DIRECTORY, lock_root=host_lock.ROOT, owner=0):
    try:
        answer = provided_ledger.release("update", stamp, block, destroy, ledger_directory, lock_root, owner)
    except provided_ledger.Refused as refused:
        raise shared.Refused(refused.reason, detail=refused.detail) from None
    except ValueError:
        raise shared.Refused("update-failed", "authority") from None
    return {"changed": False, "state": "released" if answer["released"] else "held" if answer["held"] else "absent", "packages": 0, "transaction": 0,
            "rebooted": False, "settings": answer["settings"]}


def execute(operation, owner, digest, release_name, policy, repositories=(), pin=None, root=ROOT, tree_ca=None, *, stamp=None, block="",
            rollback=False, destroy="", ledger_directory=provided_ledger.DIRECTORY, lock_root=host_lock.ROOT, ledger_owner=0):
    stamp = stamp_of(stamp)
    keyed = isinstance(block, str) and provided_ledger.BLOCK.fullmatch(block) and isinstance(rollback, bool)
    if stamp is None or not keyed:
        raise shared.Refused("update-failed", "authority")
    if operation in ("release", "inspect") and os.geteuid() == 0:
        if (operation == "release") != bool(destroy):
            raise shared.Refused("update-failed", "authority")
        return release_record(stamp, block, destroy, ledger_directory, lock_root, ledger_owner)
    release = release_name
    if not valid_request(operation, owner, digest, release, policy, repositories):
        raise shared.Refused("update-failed", "authority")
    if policy == "toLatest" and pin not in (None, {"subscriptionManager": {}}):
        raise shared.Refused("update-failed", "authority")
    tree = tree_pin(pin, release, None)
    if tree is None and tree_ca is not None or tree is not None and (tree_ca is None) == (operation == "apply"):
        raise shared.Refused("update-failed", "authority")
    held = ledger_of(operation, stamp, block, digest, rollback, ledger_directory, lock_root, ledger_owner)
    with directory(root, operation != "observe") as descriptor, held as ledger:
        receipt = Receipt(descriptor, owner, digest, release if policy == "toLatest" else None)
        current = receipt.read()
        held = UNSET if policy == "toLatest" else release
        if current is not None and "pin" in current and (pin is None or current["pin"] not in (held, "setting")):
            raise shared.Refused("update-pin-unproved", "receipt")
        with tree_certificate(root, descriptor, owner, tree_ca) as certificate:
            if tree:
                tree.certificate = certificate
            update = Update(receipt, owner, release, policy, tuple(repositories), pin == {"subscriptionManager": {}}, tree=tree, ledger=ledger)
            answer = run(update, operation, current)
            return dict(answer, recorded=ledger is None or ledger.own is not None)


def run(update, operation, current):
    if operation == "observe":
        return update.observe(current)
    if operation == "apply":
        return update.apply(current)
    if current is None or current["state"] == "pending":
        raise shared.Refused("update-reboot", "boot-proof")
    outcome = update.finish(current, current["state"] == "upgraded")
    if outcome["state"] != "complete":
        raise shared.Refused("update-reboot", "boot-proof")
    return outcome
