"""Exercise the persistent DNF release policy: its filter, transaction audit, list derivation and publication."""

from contextlib import contextmanager, nullcontext
import hashlib
import inspect
import json
import os
from pathlib import Path
from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import dnf_release_policy as plugin
from ansible_collections.bootwright.core.plugins.module_utils import managedos_release_index as native
from ansible_collections.bootwright.core.plugins.module_utils.managedos_update_worker import Refused

SHA256, SHA1 = 2, 1
URL = "https://192.0.2.1:8443/os/trees/rhel-9-8-dvd/ctx-cccccccccccccccccccccccccccccccc/tree"


class DNFError(Exception):
    pass


class BasePlugin:
    def __init__(self, base, _cli=None):
        self.base = base


DNF = SimpleNamespace(Plugin=BasePlugin, exceptions=SimpleNamespace(Error=DNFError))


def package(name, version, release="1.el9", digest="a", epoch=0, arch="x86_64", kind=SHA256):
    return SimpleNamespace(name=name, version=version, release=release, arch=arch, epoch=epoch, reponame="dvd",
                           chksum=(kind, bytes.fromhex(digest * 64)) if digest else None)


def row(p):
    return [p.name, p.epoch, p.version, p.release, p.arch, p.chksum[1].hex()]


IDENTITY = package("redhat-release", "9.8", "0.5.el9", "e")
KERNEL = package("kernel", "5.14.0", "611.el9", "b")


def listing(*packages, release="9.8"):
    return json.dumps({"release": release, "architecture": os.uname().machine,
                       "packages": [row(p) for p in packages]}).encode()


class Query(list):
    def available(self):
        return self

    def installed(self):
        return Query(self.installed_packages)

    def union(self, other):
        return Query(list(self) + [p for p in other if p not in self])

    def filter(self, name=None, reponame=None, obsoletes=None):
        if obsoletes is not None:
            names = {p.name for p in obsoletes}
            return Query(p for p in self if names & set(getattr(p, "obsoletes", ())))
        if reponame is not None:
            return Query(p for p in self if p.reponame in reponame)
        return Query(p for p in self if p.name == name or isinstance(name, list) and p.name in name)


def loaded(monkeypatch, available, installed="9.6", approved=(IDENTITY, KERNEL), root="/"):
    monkeypatch.setattr(plugin, "read_list", lambda *_: listing(*approved))
    query = Query(available)
    query.installed_packages = [package("redhat-release", installed)]
    excludes = []
    base = SimpleNamespace(conf=SimpleNamespace(installroot=root),
                           sack=SimpleNamespace(query=lambda: query, add_excludes=excludes.extend))
    instance = plugin.plugin_class(DNF, SHA256, "/plugins/" + plugin.LIST)(base)
    instance.sack()
    return instance, excludes


def test_the_filter_polices_only_listed_names_and_admits_exact_builds_or_the_minors_fixes(monkeypatch):
    admitted = [KERNEL, package("kernel", "5.14.0", "611.5.1.el9_8", "c"), package("kernel", "5.14.0", "611.9.1.el9_8.1", "d"),
                IDENTITY, package("cephadm", "19.2.1", "222.el9cp", "f"), package("ceph-common", "19.2.1", "1.el9", "f")]
    admitted += [package("librados2", "19.2.1", "222.el9cp", "f"), package("nodejs", "20.1", "1.module+el9.8.0+1+a", "a")]
    refused = [package("kernel", "5.14.0", "620.el9_9", "c"),
               package("nodejs", "20.2", "1.module+el9.9.0+2+b", "c"), package("kernel", "5.14.0", "611.el9", "c"),
               package("kernel", "5.14.0", "611.el9", "b", epoch=1), package("kernel", "5.14.0", "630.el9", "b"),
               package("kernel", "5.14.0", "611.1.el9_80", "c"), package("kernel", "5.14.0", "611.el9", "b", kind=SHA1),
               package("kernel", "5.14.0", "611.el9", None), package("redhat-release", "9.9", "0.1.el9", "e")]
    approved = (IDENTITY, KERNEL, package("librados2", "16.2.4", "5.el9"), package("nodejs", "20.1", "1.module+el9.8.0+1+a"))
    instance, excludes = loaded(monkeypatch, admitted + refused, approved=approved)
    assert excludes == refused
    assert instance.base.bootwright_release_policy == hashlib.sha256(listing(*approved)).hexdigest()


def test_a_build_of_another_name_replaces_a_listed_package_only_with_a_fix_of_the_minor(monkeypatch):
    def renaming(name, release):
        return SimpleNamespace(**dict(vars(package(name, "2", release, "d")), obsoletes=("kernel",)))

    later, fix, ceph = renaming("kernel-next", "1.el9_9"), renaming("kernel-fixed", "1.el9_8"), renaming("kernel-ibm", "1.el9cp")
    excludes = loaded(monkeypatch, [KERNEL, later, fix, ceph])[1]
    assert excludes == [later]


def test_the_filter_and_audit_touch_nothing_outside_the_host_root(monkeypatch):
    instance, excludes = loaded(monkeypatch, [package("kernel", "5.14.0", "620.el9_9", "c")], root="/mnt/sysimage")
    assert excludes == [] and not hasattr(instance.base, "bootwright_release_policy")
    instance.resolved()
    instance.pre_transaction()


def test_the_audit_refuses_a_resolved_build_outside_the_pinned_release(monkeypatch):
    fix = package("kernel", "5.14.0", "611.5.1.el9_8", "c")
    instance = loaded(monkeypatch, [], installed="9.8")[0]
    instance.base.transaction = SimpleNamespace(install_set=[fix, package("cephadm", "19.2.1", "222.el9cp")], remove_set=[])
    instance.resolved()
    instance.base.transaction.install_set = [package("kernel", "5.14.0", "620.el9_9", "c")]
    with pytest.raises(DNFError, match="violates"):
        instance.resolved()


@pytest.mark.parametrize("installed, installing, removing, allowed", [
    ("9.6", [IDENTITY, KERNEL], [package("redhat-release", "9.6")], True),
    ("9.6", [KERNEL], [], False),
    ("9.6", [], [package("chrony", "4.5")], True),
    ("9.8", [KERNEL], [], True),
    ("9.8", [], [IDENTITY], False),
    ("9.8", [package("redhat-release", "9.9", "0.1.el9", "e")], [IDENTITY], False),
    ("9.9", [KERNEL], [], False),
    ("8.10", [KERNEL], [], False),
])
def test_the_release_identity_only_moves_to_the_pinned_minor(installed, installing, removing, allowed):
    transaction = SimpleNamespace(install_set=installing, remove_set=removing)
    if allowed:
        plugin.check_identity(transaction, installed, "9.8")
    else:
        with pytest.raises(ValueError):
            plugin.check_identity(transaction, installed, "9.8")


def test_a_list_changed_before_the_transaction_refuses_it(monkeypatch, tmp_path):
    (tmp_path / plugin.LIST).write_bytes(listing(IDENTITY, KERNEL))
    base = loaded(monkeypatch, [], installed="9.8")[0].base
    base.transaction = SimpleNamespace(install_set=[KERNEL], remove_set=[])
    instance = plugin.plugin_class(DNF, SHA256, str(tmp_path / plugin.LIST))(base)
    monkeypatch.setattr(plugin, "read_list", lambda _, path: Path(path).read_bytes())
    instance.sack()
    instance.pre_transaction()
    instance.transaction()
    (tmp_path / plugin.LIST).write_bytes(listing(IDENTITY))
    with pytest.raises(DNFError, match="Cannot prove"):
        instance.pre_transaction()


def test_the_list_refuses_ambiguous_identity_another_release_or_no_release_package():
    with pytest.raises(ValueError, match="ambiguous"):
        plugin.parse_list(listing(IDENTITY, KERNEL, package("kernel", "5.14.0", "611.el9", "c")), os.uname().machine)
    with pytest.raises(ValueError, match="invalid"):
        plugin.parse_list(listing(IDENTITY), os.uname().machine, "9.9")
    with pytest.raises(ValueError, match="lacks"):
        plugin.parse_list(listing(KERNEL), os.uname().machine)
    assert plugin.fix_tag("10.2").search("1.el10_2") and not plugin.fix_tag("10.2").search("1.el10_20")


@pytest.mark.parametrize("packages, cause", [
    ([KERNEL, package("kernel", "5.14.0", "611.el9", None)], "checksum"),
    ([KERNEL, package("kernel", "5.14.0", "611.el9", "b", kind=SHA1)], "checksum"),
    ([KERNEL, package("kernel", "5.14.0", "611.el9", "c")], "ambiguous"),
])
def test_the_derived_list_needs_one_sha256_per_build(packages, cause):
    with pytest.raises(Refused) as error:
        native.package_rows(packages, SHA256)
    assert (error.value.reason, error.value.cause) == ("update-package-index", cause)


class Repos(dict):
    def __init__(self, unreadable=()):
        super().__init__()
        self.unreadable = unreadable

    def add_new_repo(self, repository_id, conf, baseurl=(), **options):
        def load():
            if repository_id in self.unreadable:
                raise DNFError(repository_id)
        self[repository_id] = SimpleNamespace(baseurl=baseurl, load=load, conf=conf, **options)
        return self[repository_id]


def fake_tree(available, unreadable=(), host_repos=()):
    available = [SimpleNamespace(**dict(vars(p), reponame="bootwright-tree-appstream")) if p.reponame == "dvd" else p for p in available]
    repos = Repos(unreadable)
    for name in host_repos:
        repos[name] = SimpleNamespace()
    queries = []

    def query(flags=0):
        queries.append(flags)
        selected = Query(p for p in available)
        selected.installed_packages = []
        return selected

    base = SimpleNamespace(conf=SimpleNamespace(read=lambda: None), repos=repos, fill_sack=lambda **_: None,
                           sack=SimpleNamespace(query=query))
    dnf = SimpleNamespace(Base=lambda: nullcontext(base), exceptions=SimpleNamespace(Error=DNFError))
    hawkey = SimpleNamespace(IGNORE_EXCLUDES=7, CHKSUM_SHA256=SHA256)
    return dnf, hawkey, repos, queries


def test_the_list_is_read_from_the_two_dvd_repositories_over_verified_tls(monkeypatch):
    monkeypatch.setattr(native, "release_key", lambda: "file://" + native.RELEASE_KEY)
    tree_kernel, tree_identity = (SimpleNamespace(**dict(vars(p), reponame="bootwright-tree-baseos")) for p in (KERNEL, IDENTITY))
    dnf, hawkey, repos, queries = fake_tree([tree_kernel, tree_identity, SimpleNamespace(**dict(vars(package("ceph-common", "19.2.1")), reponame="ceph"))])
    data = native.read_tree(dnf, hawkey, URL, "/etc/bootwright/provided-updates/owner.tree-ca.pem", "9.8")
    assert plugin.parse_list(data, os.uname().machine, "9.8").packages == {tuple(row(KERNEL)), tuple(row(IDENTITY))}
    assert queries == [7]
    for repository_id, variant in native.TREE_REPOSITORIES:
        repo = repos[repository_id]
        assert repo.baseurl == [URL + "/" + variant] and repo.sslverify is True and repo.gpgcheck is True
        assert repo.sslcacert == "/etc/bootwright/provided-updates/owner.tree-ca.pem" and repo.metadata_expire == 0
        assert repo.gpgkey == ["file://" + native.RELEASE_KEY] and repo.proxy == ""


@pytest.mark.parametrize("tree, cause", [
    (dict(unreadable=("bootwright-tree-appstream",), available=[KERNEL, IDENTITY]), "metadata@bootwright-tree-appstream"),
    (dict(host_repos=("bootwright-tree-baseos",), available=[KERNEL, IDENTITY]), "repository@bootwright-tree-baseos"),
    (dict(available=[KERNEL]), "release"),
    (dict(available=[KERNEL, package("redhat-release", "9.9", "0.1.el9", "e")]), "release"),
])
def test_an_unreadable_or_foreign_dvd_refuses_the_package_list(monkeypatch, tree, cause):
    monkeypatch.setattr(native, "release_key", lambda: "file://" + native.RELEASE_KEY)
    dnf, hawkey = fake_tree(**tree)[:2]
    with pytest.raises(Refused) as error:
        native.read_tree(dnf, hawkey, URL, "/ca.pem", "9.8")
    assert (error.value.reason, error.value.cause) == ("update-package-index", cause)


@contextmanager
def open_directory(path):
    descriptor = os.open(path, native.DIRECTORY)
    try:
        yield descriptor
    finally:
        os.close(descriptor)


def published(monkeypatch, tmp_path, data):
    directory = tmp_path / "dnf-plugins"
    directory.mkdir()
    monkeypatch.setattr(native, "trusted_directory", open_directory)
    monkeypatch.setattr(native, "native_path", lambda _: str(directory))
    monkeypatch.setattr(native, "read_tree", lambda *_: data)
    monkeypatch.setattr(plugin, "read_list", lambda fd, name: (Path(os.readlink("/proc/self/fd/" + str(fd))) / name).read_bytes())
    return directory, native.PackageTree({"url": URL}, "9.8", "/ca.pem")


def test_publication_replaces_its_own_policy_and_refuses_a_foreign_plugin(monkeypatch, tmp_path):
    data = listing(IDENTITY, KERNEL)
    directory, tree = published(monkeypatch, tmp_path, data)
    plugin_file, list_file = directory / native.PLUGIN, directory / plugin.LIST
    plugin_file.write_bytes(b"# another owner's plugin\n")
    with pytest.raises(Refused) as error:
        tree.prepare(DNF, None)
    assert (error.value.reason, error.value.cause) == ("update-package-policy", "foreign")
    assert plugin_file.read_bytes() == b"# another owner's plugin\n" and not list_file.exists()

    plugin_file.write_bytes(plugin.MARKER + b"\nolder build\n")
    list_file.write_bytes(listing(IDENTITY))
    digest = tree.prepare(DNF, None)
    assert digest == hashlib.sha256(data).hexdigest() and list_file.read_bytes() == data
    assert plugin_file.read_bytes() == inspect.getsource(plugin).encode()
    assert tree.prepare(DNF, None) == digest
    tree.prove(DNF, digest)
    for drift in (lambda: list_file.write_bytes(listing(IDENTITY)), lambda: plugin_file.write_bytes(plugin.MARKER + b"\n")):
        drift()
        with pytest.raises(Refused) as error:
            tree.prove(DNF, digest)
        assert (error.value.reason, error.value.cause) == ("update-package-policy", "read-back")
        tree.prepare(DNF, None)
    native.PackageTree.prove_loaded(SimpleNamespace(bootwright_release_policy=digest), digest)
    with pytest.raises(Refused) as error:
        native.PackageTree.prove_loaded(SimpleNamespace(), digest)
    assert error.value.cause == "not-loaded"


def native_dnf(tmp_path, plugins=True, pluginpath=None, enabled=None):
    path = str(tmp_path / "native")
    conf = SimpleNamespace(read=lambda: None, installroot="/", plugins=plugins,
                           pluginpath=pluginpath if pluginpath is not None else [path])

    class Config:
        @staticmethod
        def has_option(section, option):
            return enabled is not None and (section, option) == ("main", "enabled")

        @staticmethod
        def getboolean(section, option):
            return enabled

    class Plugin:
        @classmethod
        def read_config(cls, conf):
            return Config()

    return SimpleNamespace(const=SimpleNamespace(PLUGINPATH=path), Base=lambda: nullcontext(SimpleNamespace(conf=conf)),
                           Plugin=Plugin), path


def test_a_disabled_or_shadowed_plugin_refuses_publication(tmp_path):
    dnf, path = native_dnf(tmp_path)
    assert native.native_path(dnf) == path
    shadow = tmp_path / "other"
    shadow.mkdir()
    (shadow / native.PLUGIN).write_bytes(b"")
    for case in (dict(plugins=False), dict(pluginpath=[str(tmp_path / "elsewhere")]), dict(enabled=False),
                 dict(pluginpath=[str(shadow), path])):
        dnf = native_dnf(tmp_path, **case)[0]
        with pytest.raises(ValueError):
            native.native_path(dnf)


def test_the_frozen_tree_selection_is_closed():
    tree = {"certificateRef": "artifacts-tls", "media": "rhel-9.8-x86_64-dvd.iso", "profile": "rhel-9-8-dvd",
            "publicationPath": "/var/lib/bootwright-hosted/c/services/artifact-server/a/public/os/trees/rhel-9-8-dvd/ctx-cccccccccccccccccccccccccccccccc/tree",
            "url": URL}
    assert native.valid_tree(tree)
    for change in ({"url": URL.replace("https", "http")}, {"url": URL + "\n"}, {"url": URL.replace("rhel-9-8-dvd", "x")},
                   {"profile": "other"}, {"publicationPath": tree["publicationPath"].replace("ctx-" + "c" * 32, "ctx-" + "e" * 32)},
                   {"extra": "x"}, {"url": "https://h/a b/os/trees/rhel-9-8-dvd/ctx-cccccccccccccccccccccccccccccccc/tree"}):
        assert not native.valid_tree(dict(tree, **change))


def test_withdraw_requires_the_owned_plugin_before_removing_a_list(tmp_path, monkeypatch):
    data = listing(IDENTITY, KERNEL)
    directory, _tree = published(monkeypatch, tmp_path, data)
    plugin_file, list_file = directory / native.PLUGIN, directory / plugin.LIST
    list_file.write_bytes(data)
    with pytest.raises(Refused) as error:
        native.withdraw(DNF)
    assert (error.value.reason, error.value.cause) == ("update-package-policy", "foreign")
    assert list_file.read_bytes() == data

    plugin_file.write_bytes(inspect.getsource(plugin).encode())
    list_file.write_bytes(b"foreign")
    with pytest.raises(Refused) as error:
        native.withdraw(DNF)
    assert error.value.reason == "update-package-policy"
    assert plugin_file.exists() and list_file.read_bytes() == b"foreign"

    list_file.write_bytes(data)
    unlink = os.unlink

    def interrupted(name, **kwargs):
        if name == native.PLUGIN:
            raise OSError("interrupted before removing ownership mark")
        return unlink(name, **kwargs)

    monkeypatch.setattr(native.os, "unlink", interrupted)
    with pytest.raises(Refused):
        native.withdraw(DNF)
    assert plugin_file.exists() and not list_file.exists()

    monkeypatch.setattr(native.os, "unlink", unlink)
    native.withdraw(DNF)
    native.withdraw(DNF)
    assert not plugin_file.exists() and not list_file.exists()
