"""Test bounded native resolution policy without host metadata or package effects."""

import copy
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from ansible_collections.bootwright.core.plugins.module_utils import (
    bounded_process,
    native_resolution as native,
)


def package(name, version="2", release="1", arch="x86_64"):
    return SimpleNamespace(
        name=name, epoch=0, version=version, release=release, arch=arch
    )


def compare(left, right):
    return (left > right) - (left < right)


class NativeResolution(unittest.TestCase):
    def request(self, root):
        record = native.identity(root)
        record["source"] = dict(
            id="root-source",
            url="https://publisher.example.test/root.rpm",
            sha256="a" * 64,
            bytes=64,
        )
        record["signer"] = "b" * 40
        return dict(
            platform=dict(os="rhel", release="9.8", architecture="amd64"),
            versions=dict(ceph="latest"),
            requirements={},
            plan=dict(packages=[record], repositories=[]),
        )

    def assemble(self, request, root, before, inbound, outbound, requested="latest"):
        return native.assemble(
            request,
            before,
            [("ceph", requested, root)],
            inbound,
            outbound,
            compare,
            "4.20.0",
        )

    def test_no_action_retains_root_integrity_and_equal_inventory(self):
        root = package("cephadm")
        request = self.request(root)
        plan = self.assemble(request, root, [native.identity(root)], [], [])
        self.assertEqual(plan["solver"], "dnf4")
        self.assertEqual(plan["beforeSHA256"], plan["afterSHA256"])
        self.assertEqual(plan["packages"], request["plan"]["packages"])
        self.assertEqual(plan["actions"], [])
        native.validate_plan(plan)
        altered = copy.deepcopy(plan)
        altered["packages"][0]["source"]["sha256"] = "c" * 64
        with self.assertRaises(ValueError):
            native.validate_plan(altered)

    def test_latest_upgrade_and_explicit_root_downgrade(self):
        for old_version, requested, expected in [
            ("1", "latest", "upgrade"),
            ("3", "2", "downgrade"),
        ]:
            root = package("cephadm")
            previous = native.identity(package("cephadm", old_version))
            plan = self.assemble(
                self.request(root), root, [previous], [root], [previous], requested
            )
            self.assertEqual(plan["actions"][0]["kind"], expected)
            self.assertNotEqual(plan["beforeSHA256"], plan["afterSHA256"])
        with self.assertRaises(ValueError):
            self.assemble(self.request(root), root, [previous], [root], [previous])

    def test_reinstall_erase_architecture_and_unpaired_replacement_refused(self):
        root = package("cephadm")
        request = self.request(root)
        for before, outbound in [
            ([native.identity(root)], [native.identity(root)]),
            (
                [native.identity(root), native.identity(package("unrelated"))],
                [native.identity(package("unrelated"))],
            ),
            (
                [native.identity(package("cephadm", "1", arch="noarch"))],
                [native.identity(package("cephadm", "1", arch="noarch"))],
            ),
            ([native.identity(package("cephadm", "1"))], []),
        ]:
            with self.assertRaises(ValueError):
                self.assemble(request, root, before, [root], outbound)

    def test_unrelated_dependency_downgrade_refused(self):
        root = package("cephadm")
        dependency = package("library", "1")
        previous = native.identity(package("library", "2"))
        request = self.request(root)
        record = native.identity(dependency)
        record["source"] = dict(id="dependency-source")
        request["plan"]["packages"].append(record)
        with self.assertRaises(ValueError):
            self.assemble(
                request,
                root,
                [native.identity(root), previous],
                [dependency],
                [previous],
            )

    def test_version_only_and_exact_epoch_build_selection(self):
        value = native.identity(package("cephadm", "2.1.3", "5.el9cp"))
        for requested in ("latest", "2.1.3", "0:2.1.3-5.el9cp"):
            self.assertTrue(native.version_matches(value, requested))
        for requested in ("2.1.4", "2.1.3-6.el9cp", "1:2.1.3-5.el9cp"):
            self.assertFalse(native.version_matches(value, requested))
        self.assertEqual(native.inventory_digest([value]), native.digest([value]))

    def test_only_the_ceph_policy_selects_roots_and_only_on_rhel(self):
        with self.assertRaises(ValueError):
            native.selected_roots({"requirements": {}, "versions": {}})
        with self.assertRaises(native.UnsupportedPlatform) as refused:
            native.db_path({"os": "fedora"})
        self.assertEqual(refused.exception.os_id, "fedora")
        self.assertEqual(native.db_path({"os": "rhel"}), "/var/lib/rpm")

    def test_inspect_reports_readiness_by_presence_without_verifying_files(self):
        root = package("ceph-common", "20.2.1", "405.el9cp")
        installed = native.identity(root)
        content = {
            "format": native.FORMAT,
            "packages": [dict(installed, source={"id": "root-source"})],
        }
        plan = dict(content, digest=native.digest(content))
        request = {
            "platform": {"os": "rhel", "release": "9.8", "architecture": "amd64"},
            "snapshot": "/snapshot",
            "plan": plan,
        }
        commands = []

        def run(command, **_):
            commands.append(command)
            return bounded_process.Result(0, b"", b"")

        def inspect(inventory):
            with patch.object(native, "setup_dnf4", lambda *_, **__: None):
                with patch.object(native, "inventory4", lambda _: inventory):
                    with patch.object(native.bounded_process, "run", run):
                        return native.inspect(request, "/scratch")

        result = inspect([installed])
        self.assertTrue(result["rootsReady"])
        self.assertEqual(result["inventory"], [installed])
        # Readiness after a transaction is presence: the closure is never read
        # back and probed twice for one effect.
        self.assertEqual(commands, [])
        # A closure package the host does not carry is still not ready.
        other = native.identity(package("ceph-common", "20.2.2"))
        self.assertFalse(inspect([other])["rootsReady"])

    def test_verified_files_covers_installed_files_and_no_host_owned_path(self):
        installed = native.identity(package("cephadm", "20.2.1", "405.el9cp"))
        platform = {"os": "rhel", "release": "9.8", "architecture": "amd64"}
        commands = []

        def verify(returncode):
            def run(command, **_):
                commands.append(command)
                return bounded_process.Result(returncode, b"", b"")

            return run

        with patch.object(native.bounded_process, "run", verify(0)):
            self.assertTrue(
                native.verified_files(platform, "/snapshot", [installed], "/scratch")
            )
        self.assertEqual(len(commands), 1)
        self.assertEqual(commands[0][0], "/usr/bin/rpm")
        self.assertEqual(commands[0][2], "/snapshot/var/lib/rpm")
        # A %config file is operator-owned and a %ghost entry runtime-owned, so
        # neither is read as a defect in what the transaction installed.
        for option in ("--verify", "--noconfig", "--noghost", "--noscripts"):
            self.assertIn(option, commands[0])
        self.assertEqual(commands[0][-1], "cephadm-0:20.2.1-405.el9cp.x86_64")
        with patch.object(native.bounded_process, "run", verify(1)):
            self.assertFalse(
                native.verified_files(platform, "/snapshot", [installed], "/scratch")
            )
        # Nothing installed is nothing to prove.
        with patch.object(native.bounded_process, "run", verify(1)):
            self.assertTrue(
                native.verified_files(platform, "/snapshot", [], "/scratch")
            )


class AuthoredNativeSelections(unittest.TestCase):
    def test_native_dnf_receives_authored_coordinate_without_bootwright_parsing(self):
        import sys
        import types

        for coordinate in ("x" * 1024, "latest", "83.7-42.vendor", "not a version", "--invalid", "2:1.0~candidate-7", "absent@version"):
            seen = []
            chosen = package("nfs-ganesha")
            query = SimpleNamespace(available=lambda: [chosen])
            subject = types.ModuleType("dnf.subject")
            subject.Subject = lambda value: seen.append(("subject", value)) or SimpleNamespace(get_best_query=lambda *args, **kwargs: query)
            dnf = types.ModuleType("dnf")
            dnf.subject = subject
            base = SimpleNamespace(sack=object(), install=lambda value, **kwargs: seen.append(("install", value)))
            with patch.dict(sys.modules, {"dnf": dnf, "dnf.subject": subject}):
                self.assertEqual(native.authored_candidates(base, "nfs-ganesha", coordinate), [chosen])
            self.assertEqual(seen, [("install", "nfs-ganesha-" + coordinate), ("subject", "nfs-ganesha-" + coordinate)])

    def test_each_selected_package_has_an_actual_native_root(self):
        request = {"policy": "ceph-package-transaction-v1", "requirements": {"cephPackages": True},
                   "versions": {"ceph": "synthetic-ceph", "ansible": "synthetic-ansible", "nfsGanesha": "synthetic-nfs",
                                "license": "latest", "inheritedPolicy": "latest"}}
        roots = native.selected_roots(request)
        self.assertIn(("ceph", "cephadm", "synthetic-ceph"), roots)
        self.assertIn(("ansible", "cephadm-ansible", "synthetic-ansible"), roots)
        self.assertIn(("nfsGanesha", "nfs-ganesha", "synthetic-nfs"), roots)


def rpm_package(name, repoid, version="2", release="1", requires=(), recommends=()):
    value = package(name, version, release, "noarch")
    value.repoid, value.location = repoid, "Packages/" + name + ".rpm"
    value.chksum, value.downloadsize = (8, bytes(range(32))), 64
    value.requires, value.regular_requires, value.recommends = set(requires), list(requires), set(recommends)
    return value


IBM, APPSTREAM, BASEOS = "ibm-storage-ceph", "rhel-appstream", "rhel-baseos"
SIGNERS = {IBM: native.CEPH_SIGNER, APPSTREAM: native.PLATFORM_SIGNER, BASEOS: native.PLATFORM_SIGNER}
TREE = "https://tree.example.test/"
SATELLITE = "https://satellite.example.test/pulp/content/org/env/content/dist/rhel9/9.8/x86_64/"


def providers():
    return [
        rpm_package("cephadm", IBM, "20.2.1", "405.el9cp", requires=("ibm-storage-ceph-license", "lvm2", "python3"), recommends=("podman",)),
        rpm_package("ceph-common", IBM, "20.2.1", "405.el9cp"),
        rpm_package("cephadm-ansible", IBM, "5.0.3", "1.el9cp", requires=native.PREFLIGHT_RUNTIME[:3]),
        rpm_package("ibm-storage-ceph-license", IBM, "9.1", "1.el9cp"),
        rpm_package("lvm2", BASEOS), rpm_package("python3", BASEOS),
        rpm_package("podman", APPSTREAM, "5.6.0", "1.el9_8", requires=("conmon",)), rpm_package("conmon", APPSTREAM),
        rpm_package("python3-dnf", BASEOS, requires=("python3-libdnf",)), rpm_package("python3-libdnf", BASEOS),
        rpm_package("python3-libdnf", BASEOS, version="3"),
    ] + [rpm_package(name, BASEOS) for name in ("chrony", "firewalld", "python3-pyyaml", "sos", *native.PREFLIGHT_RUNTIME[:3])]


def repository(identifier, base=None, signer=None):
    return dict(id=identifier, localPath="/repositories/" + identifier, baseURL=base or TREE + identifier,
                metadataSHA256="a" * 64, signer=signer or SIGNERS[identifier])


def solve(available, repositories, plan=None):
    """The production solve and DNF setup over a sack that honours the configured weak-dependency switch.

    With a frozen plan the sack is the plan's local payloads, as the transaction re-solves it.
    """
    import sys
    import types

    installed = [rpm_package("python3-dnf", "@System", requires=("python3-libdnf",)), rpm_package("python3-libdnf", "@System")]

    class Conf(SimpleNamespace):
        def __init__(self):
            super().__init__(substitutions={})

    class Query(tuple):
        def installed(self):
            return self.filter(repoid="@System")

        def available(self):
            return Query(pkg for pkg in self if pkg.repoid != "@System")

        def filter(self, **fields):
            if "pkg" in fields:
                return Query(pkg for pkg in self if pkg in fields["pkg"])
            if "provides" in fields:
                return Query(pkg for pkg in self if pkg.name in fields["provides"])
            return Query(pkg for pkg in self if all(getattr(pkg, key) == value for key, value in fields.items()))

    class Base:
        def __init__(self, conf):
            self.conf, self.marked, self.transaction = conf, [], None
            self.repos = SimpleNamespace(add=lambda repo: None)
            self.available = available
            self.sack = SimpleNamespace(query=lambda: Query(self.available + installed))

        def fill_sack(self, **kwargs):
            pass

        def install(self, subject, strict):
            pass

        def add_remote_rpms(self, paths, strict):
            records = [{key: record[key] for key in native.identity(available[0])} for record in plan["packages"]]
            self.available = [copy.copy(candidate) for candidate in available if native.identity(candidate) in records]
            return self.available

        def package_install(self, chosen, strict):
            self.marked.append(chosen)

        def resolve(self, allow_erasing):
            closure, pending = {}, list(self.marked)
            while pending:
                chosen = pending.pop()
                if chosen.name in closure or native.identity(chosen) in [native.identity(pkg) for pkg in installed]:
                    continue
                closure[chosen.name] = chosen
                wanted = chosen.requires | (chosen.recommends if self.conf.install_weak_deps else set())
                pending.extend(candidate for candidate in self.available if candidate.name in wanted
                               and candidate.name not in {pkg.name for pkg in installed})
            self.transaction = SimpleNamespace(install_set=list(closure.values()), remove_set=[])

    def subject(value):
        matches = [candidate for candidate in available if value in (candidate.name, candidate.name + "-" + candidate.version + "-" + candidate.release)]
        query = SimpleNamespace(available=lambda: matches)
        return SimpleNamespace(get_best_query=lambda sack, with_provides: query)

    dnf = types.ModuleType("dnf")
    dnf.__version__ = "4.14.0"
    dnf.conf = SimpleNamespace(Conf=Conf)
    dnf.Base = Base
    dnf.repo = SimpleNamespace(Repo=lambda identifier, conf: SimpleNamespace(enable=lambda: None))
    dnf.subject = SimpleNamespace(Subject=subject)
    modules = {"dnf": dnf, "dnf.conf": dnf.conf, "dnf.subject": dnf.subject,
               "rpm": SimpleNamespace(labelCompare=compare),
               "hawkey": SimpleNamespace(chksum_name=lambda algorithm: "SHA256")}
    request = {"policy": "ceph-package-transaction-v1", "requirements": {"cephPackages": True}, "snapshot": "/snapshot",
               "platform": dict(os="rhel", release="9.8", architecture="amd64"),
               "versions": {"ceph": "20.2.1-405.el9cp", "ansible": "5.0.3-1.el9cp", "license": "latest"},
               "repositories": repositories}
    local = None
    if plan is not None:
        request = dict(request, plan=plan)
        local = {record["source"]["id"]: "/payloads/" + record["source"]["id"] + ".rpm" for record in plan["packages"]}
    with tempfile.TemporaryDirectory() as scratch, patch.dict(sys.modules, modules):
        return native.solve4(request, scratch, local_sources=local)


class WeakDependencySolve(unittest.TestCase):
    def test_the_runtime_cephadm_only_recommends_is_installed_from_the_os_repositories(self):
        available = providers() + [rpm_package("openssl", BASEOS)]
        podman = next(candidate for candidate in available if candidate.name == "podman")
        plan = solve(available, [repository(name) for name in (BASEOS, APPSTREAM, IBM)])
        installed = {action["after"]["name"]: action["reason"] for action in plan["actions"] if action["kind"] == "install"}
        self.assertEqual(installed.get("podman"), "root")
        self.assertEqual(installed.get("conmon"), "dependency")
        self.assertIn({"key": "runtime", "requested": "latest", "package": native.identity(podman)}, plan["roots"])
        record = next(value for value in plan["packages"] if value["name"] == "podman")
        self.assertEqual(record["source"]["url"], "https://tree.example.test/rhel-appstream/Packages/podman.rpm")
        runtime = {value["name"]: value["version"] for value in plan["packages"] if value["name"] in ("python3-dnf", "python3-libdnf")}
        self.assertEqual(runtime, {"python3-dnf": "2", "python3-libdnf": "2"})
        self.assertTrue(set(runtime).isdisjoint(installed))


class RootBinding(unittest.TestCase):
    """Each root key binds one signer and its repository roles; a candidate outside them refuses."""

    def test_a_broker_root_refuses_a_foreign_repository(self):
        extra = "operator-extra"
        for openssl, repositories in [
            (rpm_package("openssl", IBM), [repository(name) for name in (BASEOS, APPSTREAM, IBM)]),
            (rpm_package("openssl", extra), [repository(name) for name in (BASEOS, APPSTREAM, IBM)]
             + [repository(extra, signer=native.PLATFORM_SIGNER)]),
            (rpm_package("openssl", BASEOS), [repository(BASEOS, signer=native.CEPH_SIGNER), repository(APPSTREAM), repository(IBM)]),
        ]:
            with self.subTest(repository=openssl.repoid), self.assertRaises(native.RootBindingRefused):
                solve(providers() + [openssl], repositories)

    def test_an_equal_broker_build_from_a_foreign_repository_refuses(self):
        repositories = [repository(name) for name in (BASEOS, APPSTREAM, IBM)]
        with self.assertRaises(native.RootBindingRefused):
            solve(providers() + [rpm_package("openssl", BASEOS), rpm_package("openssl", IBM)], repositories)

    def test_a_satellite_layout_broker_root_resolves(self):
        repositories = [repository(BASEOS, SATELLITE + "baseos/os"), repository(APPSTREAM, SATELLITE + "appstream/os"),
                        repository(IBM, "https://publisher.example.test/ceph")]
        plan = solve(providers() + [rpm_package("openssl", BASEOS)], repositories)
        record = next(value for value in plan["packages"] if value["name"] == "openssl")
        self.assertEqual(record["signer"], native.PLATFORM_SIGNER)
        self.assertEqual(record["source"]["url"], SATELLITE + "baseos/os/Packages/openssl.rpm")

    def test_a_provider_root_from_a_rhel_repository_refuses(self):
        available = [candidate for candidate in providers() if candidate.name != "cephadm"]
        available += [rpm_package("cephadm", APPSTREAM, "20.2.1", "405.el9cp"), rpm_package("openssl", BASEOS)]
        with self.assertRaises(native.RootBindingRefused):
            solve(available, [repository(name) for name in (BASEOS, APPSTREAM, IBM)])

    def test_a_frozen_plan_root_outside_its_binding_refuses_the_local_resolution(self):
        available = providers() + [rpm_package("openssl", BASEOS)]
        repositories = [repository(name) for name in (BASEOS, APPSTREAM, IBM)]
        plan = solve(available, repositories)
        for candidate in available:
            candidate.repoid = "@commandline"
        self.assertEqual(solve(available, [], plan)["roots"], plan["roots"])
        native.bound_roots(plan)
        for damage in ("signer", "url", "missing"):
            altered = copy.deepcopy(plan)
            broker = next(value for value in altered["packages"] if value["name"] == "openssl")
            if damage == "signer":
                broker["signer"] = native.CEPH_SIGNER
            elif damage == "url":
                broker["source"]["url"] = TREE + IBM + "/Packages/openssl.rpm"
            else:
                altered["packages"].remove(broker)
            with self.subTest(damage=damage), self.assertRaises(native.RootBindingRefused):
                native.bound_roots(altered)
            if damage != "missing":
                with self.subTest(damage=damage, site="local"), self.assertRaises(native.RootBindingRefused):
                    solve(available, [], altered)
