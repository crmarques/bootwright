"""Derive a hosted DVD's package list and publish it with the persistent DNF release policy."""

from __future__ import annotations

import contextlib
import fcntl
import hashlib
import inspect
import os
import re
import secrets
import stat
from types import SimpleNamespace

from ansible_collections.bootwright.core.plugins.module_utils import dnf_release_policy as plugin
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical
from ansible_collections.bootwright.core.plugins.module_utils.managedos_update_worker import Refused
from ansible_collections.bootwright.core.plugins.module_utils.package_tree import owned_suffix

PLUGIN = plugin.NAME + ".py"
DIRECTORY = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC
TREE_IDS = ("bootwright-tree-baseos", "bootwright-tree-appstream")
TREE_REPOSITORIES = tuple(zip(TREE_IDS, ("BaseOS", "AppStream")))
RELEASE_KEY = "/etc/pki/rpm-gpg/RPM-GPG-KEY-redhat-release"
TREE_URL = re.compile(r"https://[A-Za-z0-9.:\[\]-]{1,262}(?:/[A-Za-z0-9._~%-]{1,255}){0,16}/os/trees/[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?/ctx-[0-9a-f]{32}/tree")


def valid_tree(value):
    keys = {"certificateRef", "media", "profile", "publicationPath", "url"}
    if not (isinstance(value, dict) and set(value) == keys and all(isinstance(value[key], str) and value[key] for key in keys)
            and len(value["url"]) <= 2048 and TREE_URL.fullmatch(value["url"]) is not None):
        return False
    suffix = owned_suffix(value["profile"], value["url"])
    return bool(suffix) and value["publicationPath"].endswith("/public" + suffix)


@contextlib.contextmanager
def trusted_directory(path):
    with contextlib.ExitStack() as stack:
        descriptor = os.open("/", DIRECTORY)
        stack.callback(os.close, descriptor)
        for name in path.split("/")[1:]:
            if not name:
                continue
            descriptor = os.open(name, DIRECTORY, dir_fd=descriptor)
            stack.callback(os.close, descriptor)
            info = os.fstat(descriptor)
            if info.st_uid != 0 or info.st_mode & 0o022:
                raise ValueError("unsafe directory ownership")
        yield descriptor


def publish(directory, name, data):
    temporary = "." + secrets.token_hex(16)
    fd = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_CLOEXEC, 0o644, dir_fd=directory)
    try:
        with os.fdopen(fd, "wb") as stream:
            os.fchmod(stream.fileno(), 0o644)
            stream.write(data)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, name, src_dir_fd=directory, dst_dir_fd=directory)
        os.fsync(directory)
    finally:
        with contextlib.suppress(FileNotFoundError):
            os.unlink(temporary, dir_fd=directory)


def read_optional(directory, name):
    try:
        return plugin.read_list(directory, name)
    except FileNotFoundError:
        return None


def owned(source):
    return source is None or plugin.MARKER in source.splitlines()


def native_path(dnf):
    """The native plugin directory DNF loads this plugin from, refusing a disabled or shadowed plugin."""
    path = dnf.const.PLUGINPATH
    with dnf.Base() as base:
        base.conf.read()
        if base.conf.installroot != "/" or not base.conf.plugins or path not in base.conf.pluginpath:
            raise ValueError("native DNF plugin directory is unavailable")
        for directory in base.conf.pluginpath:
            if directory != path and os.path.lexists(os.path.join(directory, PLUGIN)):
                raise ValueError("DNF has another plugin with the same name")
        identity = SimpleNamespace(name=plugin.NAME, config_name=None)
        config = dnf.Plugin.read_config.__func__(identity, base.conf)
        if config.has_option("main", "enabled") and not config.getboolean("main", "enabled"):
            raise ValueError("the DNF plugin is disabled")
    return path


def release_key():
    try:
        info = os.stat(RELEASE_KEY, follow_symlinks=False)
    except OSError:
        raise Refused("update-package-index", "release-key") from None
    if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
        raise Refused("update-package-index", "release-key")
    return "file://" + RELEASE_KEY


def add_tree_repositories(base, url, certificate):
    """Add the two DVD repositories to this Base only; nothing reaches /etc/yum.repos.d."""
    key = release_key()
    for repository_id, variant in TREE_REPOSITORIES:
        if repository_id in base.repos:
            raise Refused("update-package-index", "repository@" + repository_id)
        base.repos.add_new_repo(repository_id, base.conf, baseurl=[url + "/" + variant], sslcacert=certificate,
                                sslverify=True, gpgcheck=True, gpgkey=[key], metadata_expire=0,
                                skip_if_unavailable=False, proxy="")
    return TREE_IDS


def package_rows(packages, sha256_type):
    rows = {}
    for package in packages:
        checksum = package.chksum
        if not checksum or checksum[0] != sha256_type:
            raise Refused("update-package-index", "checksum")
        identity = (package.name, package.epoch, package.version, package.release, package.arch)
        digest = checksum[1].hex()
        if rows.setdefault(identity, digest) != digest:
            raise Refused("update-package-index", "ambiguous")
    return [list(identity) + [digest] for identity, digest in sorted(rows.items())]


def package_list(rows, release):
    data = canonical({"release": release, "architecture": os.uname().machine, "packages": rows})
    try:
        plugin.parse_list(data, os.uname().machine, release)
    except ValueError:
        raise Refused("update-package-index", "release") from None
    return data


def read_tree(dnf, hawkey, url, certificate, release):
    """The tree repositories' packages, read without host repositories, plugins or excludes."""
    with dnf.Base() as base:
        base.conf.read()
        repositories = add_tree_repositories(base, url, certificate)
        for repository_id in repositories:
            try:
                base.repos[repository_id].load()
            except dnf.exceptions.Error:
                raise Refused("update-package-index", "metadata@" + repository_id) from None
        try:
            base.fill_sack(load_system_repo=False)
        except dnf.exceptions.Error:
            raise Refused("update-package-index", "metadata") from None
        packages = base.sack.query(flags=hawkey.IGNORE_EXCLUDES).available().filter(reponame=list(repositories))
        return package_list(package_rows(packages, hawkey.CHKSUM_SHA256), release)


def withdraw(dnf):
    """Withdraw the package list before the plugin that proves ownership, so a retry can finish a partial withdrawal."""
    try:
        with trusted_directory(native_path(dnf)) as directory:
            fcntl.flock(directory, fcntl.LOCK_EX | fcntl.LOCK_NB)
            source = read_optional(directory, PLUGIN)
            data = read_optional(directory, plugin.LIST)
            if source is None and data is None:
                return
            if source is None or not owned(source):
                raise Refused("update-package-policy", "foreign")
            if data is not None:
                plugin.parse_list(data, os.uname().machine)
                os.unlink(plugin.LIST, dir_fd=directory)
                os.fsync(directory)
            os.unlink(PLUGIN, dir_fd=directory)
            os.fsync(directory)
    except Refused:
        raise
    except (OSError, ValueError, RecursionError, dnf.exceptions.Error):
        raise Refused("update-package-policy", "install") from None


class PackageTree:
    """Bind the hosted DVD's package set to the installed plugin and its live solver."""

    def __init__(self, tree, release, certificate=None):
        self.url = tree["url"]
        self.release = release
        self.certificate = certificate

    def repositories(self, base):
        return add_tree_repositories(base, self.url, self.certificate)

    def prepare(self, dnf, hawkey):
        """Derive the list over verified TLS, publish it beside the plugin, and return its digest."""
        data = read_tree(dnf, hawkey, self.url, self.certificate, self.release)
        source = inspect.getsource(plugin).encode()
        try:
            with trusted_directory(native_path(dnf)) as directory:
                fcntl.flock(directory, fcntl.LOCK_EX | fcntl.LOCK_NB)
                existing = read_optional(directory, PLUGIN)
                if not owned(existing):
                    raise Refused("update-package-policy", "foreign")
                if read_optional(directory, plugin.LIST) != data:
                    publish(directory, plugin.LIST, data)
                if existing != source:
                    publish(directory, PLUGIN, source)
        except Refused:
            raise
        except (OSError, ValueError, dnf.exceptions.Error):
            raise Refused("update-package-policy", "install") from None
        digest = hashlib.sha256(data).hexdigest()
        self.prove(dnf, digest)
        return digest

    def prove(self, dnf, digest):
        try:
            with trusted_directory(native_path(dnf)) as directory:
                if read_optional(directory, PLUGIN) != inspect.getsource(plugin).encode():
                    raise ValueError("the DNF plugin changed")
                data = read_optional(directory, plugin.LIST)
                if data is None or hashlib.sha256(data).hexdigest() != digest:
                    raise ValueError("the package list changed")
                plugin.parse_list(data, os.uname().machine, self.release)
        except (OSError, ValueError, RecursionError, dnf.exceptions.Error):
            raise Refused("update-package-policy", "read-back") from None

    @staticmethod
    def prove_loaded(base, digest):
        if getattr(base, "bootwright_release_policy", None) != digest:
            raise Refused("update-package-policy", "not-loaded")
