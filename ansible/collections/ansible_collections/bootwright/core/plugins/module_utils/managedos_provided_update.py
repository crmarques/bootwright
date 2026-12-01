"""Reconcile one owner's release-bounded update on a provided RHEL host."""

from __future__ import annotations

import contextlib
import fcntl
import json
import os
import re
import secrets
import stat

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
STATES = ("absent", "pending", "upgraded", "complete")
POLICIES = ("withinRelease", "toRelease")
IDENTITY = ("redhat-release", "redhat-release-eula")
REFUSALS = (
    "update-release-mismatch", "update-release-unavailable", "update-release-drift", "update-no-repository",
    "update-repository-missing", "update-repository-drift",
    "update-pin-unavailable", "update-pin-unproved", "update-package-index", "update-package-policy",
    "update-foreign", "update-unavailable", "update-failed", "update-reboot",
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


def prove_release(release, path=shared.OS_RELEASE, earlier=False):
    """Require RHEL at the release, or before a move to it an earlier minor of its major; return VERSION_ID."""
    with open(path, "rb") as stream:
        data = stream.read(shared.MAX_OS_RELEASE + 1)
    if len(data) > shared.MAX_OS_RELEASE:
        raise shared.Refused("update-release-mismatch", detail="unknown")
    values = dict(line.split("=", 1) for line in data.decode("utf-8", "replace").splitlines()
                  if line.startswith(("ID=", "VERSION_ID=")))
    found = values.get("VERSION_ID", "").strip().strip("\"'")
    if values.get("ID", "").strip().strip("\"'") != "rhel" or found != release and not (earlier and earlier_minor(found, release)):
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


def converge_pin(release, before_set, unfinished=False):
    """Repeat an interrupted setter to finish its local repo/cache updates as well."""
    if release not in rhsm.offered(read_rhsm_release("--list")):
        raise shared.Refused("update-pin-unavailable")
    if read_pin() == release and not unfinished:
        return
    before_set()
    try:
        code = rhsm.bounded_run(release_command("--set=" + release), rhsm.RELEASE_CEILING)
    except (rhsm.Refused, OSError):
        raise shared.Refused("update-pin-unproved", "tooling") from None
    if code is None:
        raise shared.Refused("update-pin-unproved", "timeout")
    if code != 0:
        raise shared.Refused("update-pin-unproved", "set")
    prove_pin(release)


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
    if create:
        with contextlib.suppress(FileExistsError):
            os.mkdir(path, mode, dir_fd=parent)
        # Another apply may just have created the same entry. Synchronize
        # either way before a transaction can depend on the directory.
        sync_parent(path, parent)
    descriptor = os.open(path, DIRECTORY_FLAGS, dir_fd=parent)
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


def valid_pin_record(value):
    if "pin" not in value:
        return "index" not in value
    pin = value["pin"]
    if pin == "setting":
        return value["state"] == "pending" and "index" not in value
    return (isinstance(pin, str) and len(pin) <= 64 and bool(shared.RELEASE.fullmatch(pin))
            and ("index" not in value or isinstance(value["index"], str) and bool(shared.DIGEST.fullmatch(value["index"]))))


def valid_receipt(value, digest):
    return (isinstance(value, dict) and set(value) - {"pin", "index"} == {"request", "boot", "fips", "state", "packages", "transaction"}
            and value["request"] == digest and isinstance(value["boot"], str) and bool(BOOT.fullmatch(value["boot"]))
            and value["fips"] in ("0", "1") and value["state"] in STATES[1:]
            and valid_pin_record(value)
            and all(type(value[key]) is int and 0 <= value[key] <= 2147483647  # pylint: disable=unidiomatic-typecheck
                    for key in ("packages", "transaction"))
            and bool(value["packages"]) == bool(value["transaction"])
            and (value["state"] != "pending" or value["transaction"] == 0)
            and (value["state"] != "upgraded" or value["transaction"] > 0))


class Receipt:
    """A root-only receipt belonging to one original apply, beneath an opened directory."""

    def __init__(self, descriptor, owner, digest):
        self.descriptor = descriptor
        self.name = owner + ".json"
        self.digest = digest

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
        if not valid_receipt(value, self.digest):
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


def check_release_transaction(transaction, release, installed):
    """Reject an identity change other than one to the release, and a visible later RHEL content tag.

    A host on an earlier minor moves only when the transaction installs the release's own identity.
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


def upgrade(owner, release, installed, dnf, repositories=(), pin=False, tree=None):
    """Commit the inspected solver result once; do not let a second solve select different RPMs.

    A package-tree pin is (PackageTree, list digest): the solve runs under the published plugin it proves loaded.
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
        if policy:
            policy.prove_loaded(base, digest)
            base.conf.best = True
        base.upgrade_all()
        try:
            base.resolve()
        except dnf.exceptions.Error:
            raise shared.Refused("update-failed", "resolution") from None
        packages = check_release_transaction(base.transaction, release, installed)
        check_sources(packages, selected)
        if not packages:
            return False
        try:
            base.download_packages(packages)
        except dnf.exceptions.Error:
            raise shared.Refused("update-unavailable", "download") from None
        check_signatures(base, packages)
        prove_release(installed)
        if pin:
            prove_pin(release)
        if policy:
            policy.prove(dnf, digest)
        progress = Progress()
        base.do_transaction(progress)
        if progress.failed:
            raise shared.Refused("update-failed", "transaction")
    return True


def result(record, changed=False, pin=""):
    answer = {"changed": changed, "state": record["state"] if record else "absent",
              "packages": record["packages"] if record else 0,
              "transaction": record["transaction"] if record else 0,
              "rebooted": bool(record and record["state"] == "complete" and record["transaction"])}
    if pin:
        answer["pinnedRelease"] = pin
    return answer


class Update:
    """Coordinate the receipt, exact transaction and boot proof."""

    def __init__(self, receipt, owner, release, policy, repositories=(), pin=False, dnf=shared.load_dnf, tree=None,
                 hawkey=None):
        self.receipt = receipt
        self.owner = owner
        self.release = release
        self.policy = policy
        self.repositories = repositories
        self.pin = pin
        self.tree = tree
        self.dnf = dnf
        self.hawkey = hawkey or load_hawkey

    def starting_release(self):
        """Before its transaction a move to the release also admits an earlier minor."""
        return prove_release(self.release, earlier=self.policy == "toRelease")

    def finish(self, record, changed):
        prove_release(self.release)
        pin = self.prove_recorded_pin(record)
        if fips_mode() != record["fips"]:
            raise shared.Refused("update-reboot", "fips")
        self.prove_transaction(record)
        if record["state"] == "upgraded" and boot_id() != record["boot"]:
            record = dict(record, state="complete")
            self.receipt.write(record)
        return result(record, changed, pin)

    def prove_recorded_pin(self, record):
        want = self.release if self.pin or self.tree else ""
        if record.get("pin", "") != want or ("index" in record) != bool(self.tree):
            raise shared.Refused("update-pin-unproved", "receipt")
        if self.tree:
            self.tree.prove(self.dnf(), record["index"])
        elif self.pin:
            prove_pin(want)
        return want

    def prepare_pin(self, record):
        if self.tree:
            record = dict(record, pin=self.release, index=self.tree.prepare(self.dnf(), self.hawkey()))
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
        if record.get("pin") != self.release:
            return ""
        if self.tree:
            try:
                self.tree.prove(self.dnf(), record.get("index", ""))
            except shared.Refused:
                return ""
            return self.release
        return self.release if self.pin and read_pin() == self.release else ""

    def apply(self, record):
        if record is not None and record["state"] != "pending":
            return self.finish(record, record["state"] == "upgraded")
        installed = self.starting_release()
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
            tree = ((self.tree, record["index"]),) if self.tree else ()
            if upgrade(self.owner, self.release, installed, dnf, self.repositories, self.pin, *tree):
                transaction, packages = history(self.owner, dnf)
                if not transaction:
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
            return result(None)
        if record["state"] == "pending":
            self.starting_release()
            pin = self.observed_pin(record)
        else:
            prove_release(self.release)
            pin = self.prove_recorded_pin(record)
        if record["state"] == "complete" and (fips_mode() != record["fips"] or record["transaction"] and boot_id() == record["boot"]):
            raise shared.Refused("update-reboot", "boot-proof")
        return result(record, pin=pin)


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
            and isinstance(release, str) and len(release) <= 64 and shared.RELEASE.fullmatch(release)
            and isinstance(repositories, (list, tuple))
            and all(isinstance(repo, str) and shared.REPOSITORY.fullmatch(repo) for repo in repositories)
            and len(set(repositories)) == len(repositories) and os.geteuid() == 0)


def execute(operation, owner, digest, release, policy, repositories=(), pin=None, root=ROOT, tree_ca=None):
    if not valid_request(operation, owner, digest, release, policy, repositories):
        raise shared.Refused("update-failed", "authority")
    tree = tree_pin(pin, release, None)
    if tree is None and tree_ca is not None or tree is not None and (tree_ca is None) == (operation == "apply"):
        raise shared.Refused("update-failed", "authority")
    with directory(root, operation != "observe") as descriptor:
        receipt = Receipt(descriptor, owner, digest)
        current = receipt.read()
        if current is not None and "pin" in current and (pin is None or current["pin"] not in (release, "setting")):
            raise shared.Refused("update-pin-unproved", "receipt")
        with tree_certificate(root, descriptor, owner, tree_ca) as certificate:
            if tree:
                tree.certificate = certificate
            update = Update(receipt, owner, release, policy, tuple(repositories), pin == {"subscriptionManager": {}}, tree=tree)
            return run(update, operation, current)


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
