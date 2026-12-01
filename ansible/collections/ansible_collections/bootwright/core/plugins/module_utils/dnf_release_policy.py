"""DNF 4 plugin that holds a provided RHEL host on one minor; it runs without Ansible."""
# bootwright-owned: native DNF release policy plugin

from __future__ import annotations

import fcntl
import hashlib
import json
import os
import re
import stat
import weakref

NAME = "bootwright_release_policy"
LIST = NAME + ".json"
MARKER = b"# bootwright-owned: native DNF release policy plugin"
LIMIT = 16 * 1024 * 1024
TOKEN = re.compile(r"[A-Za-z0-9_+.%~^-]{1,256}")
SHA256 = re.compile(r"[0-9a-f]{64}")
RELEASE = re.compile(r"(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)")
IDENTITY = ("redhat-release", "redhat-release-eula")


def read_list(directory, name):
    """The root-owned list file, opened without following a link and bounded."""
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC
    descriptor = os.open(name, flags, dir_fd=directory)
    with os.fdopen(descriptor, "rb") as stream:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022 or info.st_nlink != 1:
            raise ValueError("unsafe file ownership")
        data = stream.read(LIMIT + 1)
    if len(data) > LIMIT:
        raise ValueError("package list is too large")
    return data


def valid_row(row):
    return (isinstance(row, list) and len(row) == 6
            and type(row[1]) is int and 0 <= row[1] <= 4294967295  # pylint: disable=unidiomatic-typecheck
            and all(isinstance(row[i], str) and TOKEN.fullmatch(row[i]) for i in (0, 2, 3, 4))
            and isinstance(row[5], str) and SHA256.fullmatch(row[5]))


def fix_tag(release):
    """The target minor's z-stream dist tag, such as .el9_8, never .el9_80."""
    major, minor = release.split(".")
    return re.compile(r"\.el%s_%s(?![0-9])" % (major, minor))


def rhel_tag(release):
    """A Red Hat build tag of the major, such as .el9, .el9_9 or module+el9.9.0, never IBM Ceph's .el9cp."""
    major = release.split(".")[0]
    return re.compile(r"[.+]el%s(?:[._][0-9]+)*(?![0-9A-Za-z])" % major)


class Policy:
    """The parsed list: the release it pins and the exact builds it admits."""

    def __init__(self, release, packages):
        self.release = release
        self.packages = packages
        self.names = frozenset(row[0] for row in packages)
        self.tag = fix_tag(release)
        self.rhel = rhel_tag(release)

    def policed(self, package):
        return package.name in self.names and bool(self.rhel.search(package.release))

    def renames(self, package):
        """A build of another name that obsoletes a listed one is a Red Hat rename only within the minor's fixes."""
        return package.name in self.names or not self.rhel.search(package.release) or bool(self.tag.search(package.release))

    def admits(self, package, sha256_type):
        if not self.policed(package) or self.tag.search(package.release):
            return True
        checksum = package.chksum
        return bool(checksum and checksum[0] == sha256_type and (
            package.name, package.epoch, package.version, package.release, package.arch, checksum[1].hex()) in self.packages)


def parse_list(data, architecture, release=None):
    value = json.loads(data)
    if (not isinstance(value, dict) or set(value) != {"release", "architecture", "packages"}
            or not isinstance(value["release"], str) or len(value["release"]) > 64 or not RELEASE.fullmatch(value["release"])
            or release is not None and value["release"] != release or value["architecture"] != architecture
            or not isinstance(value["packages"], list) or not 0 < len(value["packages"]) <= 200000
            or not all(valid_row(row) for row in value["packages"])):
        raise ValueError("invalid package list")
    packages = {tuple(row) for row in value["packages"]}
    if len(packages) != len({row[:5] for row in packages}) or len(packages) != len(value["packages"]):
        raise ValueError("ambiguous package identity")
    if not any(row[0] == "redhat-release" and row[2] == value["release"] for row in packages):
        raise ValueError("package list lacks the release package")
    return Policy(value["release"], frozenset(packages))


def release_tuple(version):
    if not isinstance(version, str) or not RELEASE.fullmatch(version):
        raise ValueError("invalid installed RHEL release")
    return tuple(int(part) for part in version.split("."))


def check_identity(transaction, installed, release):
    """redhat-release moves only to exactly the release and is never removed; a host below it must reach it."""
    wanted, have = release_tuple(release), release_tuple(installed)
    if have[0] != wanted[0] or have > wanted:
        raise ValueError("installed RHEL release is outside the policy")
    installing = list(transaction.install_set)
    replacements = {package.name: package.version for package in installing if package.name in IDENTITY}
    if any(version != release for version in replacements.values()):
        raise ValueError("release package is outside the policy")
    if any(package.name in IDENTITY and package.name not in replacements for package in transaction.remove_set):
        raise ValueError("transaction removes the installed release identity")
    if installing and installed != release and replacements.get("redhat-release") != release:
        raise ValueError("transaction does not reach the pinned RHEL release")


def plugin_class(dnf, sha256_type, native_list):
    class ReleasePolicy(dnf.Plugin):
        name = NAME

        def __init__(self, base, cli=None):
            super().__init__(base, cli)
            self.unlock = None
            self.digest = self.policy = None
            self.installed = ()

        def active(self):
            return self.base.conf.installroot == "/"

        def sack(self):
            if not self.active():
                return
            try:
                data = read_list(None, native_list)
                self.digest = hashlib.sha256(data).hexdigest()
                self.policy = parse_list(data, os.uname().machine)
                sack = self.base.sack
                self.installed = tuple(sack.query().installed().filter(name="redhat-release"))
                available = sack.query().available()
                listed = available.filter(name=sorted(self.policy.names))
                renames = available.filter(obsoletes=listed.union(sack.query().installed().filter(name=sorted(self.policy.names))))
                sack.add_excludes([pkg for pkg in listed if not self.policy.admits(pkg, sha256_type)]
                                  + [pkg for pkg in renames if not self.policy.renames(pkg)])
                self.base.bootwright_release_policy = self.digest
            except Exception as error:  # pylint: disable=broad-exception-caught
                raise dnf.exceptions.Error("Cannot load the pinned RHEL package list") from error

        def resolved(self):
            if not self.active():
                return
            try:
                transaction = self.base.transaction
                if transaction is None or not transaction:
                    return
                if self.policy is None or len(self.installed) != 1:
                    raise ValueError("cannot identify the installed RHEL release")
                check_identity(transaction, self.installed[0].version, self.policy.release)
                if any(not self.policy.admits(pkg, sha256_type) for pkg in transaction.install_set):
                    raise ValueError("transaction contains a build outside the pinned RHEL release")
            except Exception as error:  # pylint: disable=broad-exception-caught
                raise dnf.exceptions.Error("Transaction violates the pinned RHEL release policy") from error

        def pre_transaction(self):
            if not self.active():
                return
            try:
                if self.unlock is None or not self.unlock.alive:
                    directory = os.open(os.path.dirname(native_list), os.O_RDONLY | os.O_DIRECTORY | os.O_CLOEXEC)
                    self.unlock = weakref.finalize(self, os.close, directory)
                    fcntl.flock(directory, fcntl.LOCK_SH | fcntl.LOCK_NB)
                if hashlib.sha256(read_list(None, native_list)).hexdigest() != self.digest:
                    raise ValueError("the package list changed during the transaction")
                self.resolved()
            except Exception as error:  # pylint: disable=broad-exception-caught
                self.transaction()
                raise dnf.exceptions.Error("Cannot prove the pinned RHEL package list before the DNF transaction") from error

        def transaction(self):
            if self.unlock is not None:
                self.unlock()

    return ReleasePolicy


if __name__.startswith("dnf.plugin.dynamic."):
    import dnf  # pylint: disable=import-error
    import hawkey  # pylint: disable=import-error

    ReleasePolicy = plugin_class(dnf, hawkey.CHKSUM_SHA256, os.path.join(os.path.dirname(__file__), LIST))
