"""Each signer role verifies with only the keys the request declares for it, never an ambient or embedded key."""

import hashlib
from pathlib import Path
import re
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from ansible_collections.bootwright.core.plugins.module_utils import (
    native_resolution,
    native_signatures,
)

ARMOR = "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n{}\n-----END PGP PUBLIC KEY BLOCK-----\n"


def throwaway_block(label, keys=1):
    """A test-generated armored block; the fake DNF reader derives one fingerprint per key it holds."""
    body = "\n".join(hashlib.sha256((label + str(index)).encode()).hexdigest() for index in range(keys))
    return ARMOR.format(body)


def fingerprints(block):
    return [hashlib.sha1(line.encode()).hexdigest().upper() for line in block.splitlines()[2:-1] if line]


class Key:
    def __init__(self, fingerprint):
        self.fingerprint = fingerprint
        self.raw_key = fingerprint.lower()


class FakeNative:
    """rpm and dnf doubles: a payload names the key that signed it; a check passes only on an imported key."""

    def __init__(self, test):
        self.test, self.imported, self.roots, self.closed, self.host = test, [], [], [], []
        native = self

        class Transaction:
            def __init__(self, root):
                self.root, self.keys = root, set()
                native.current = self

            def initDB(self):
                pass

            def pgpImportPubkey(self, key):
                (native.host if self.root == "/" else native.imported).append(key)
                self.keys.add(key)
                return 0

            def closeDB(self):
                pass

        class Base:
            def __init__(self, trusted):
                self.trusted = trusted

            def add_remote_rpms(self, sources, strict):
                return list(sources)

            def package_signature_check(self, path):
                return (0 if path.removeprefix("signed-by:") in self.trusted else 1,)

            def close(self):
                native.closed.append(True)

        def setup(request, scratch, repositories, installroot):
            test.assertFalse(repositories)
            test.assertTrue(installroot.startswith(scratch + "/"))
            self.roots.append(installroot)
            return Base(set(native.current.keys))

        def rawkey2infos(stream):
            return [Key(value) for value in fingerprints(stream.read().decode("ascii"))]

        crypto = SimpleNamespace(rawkey2infos=rawkey2infos)
        misc = SimpleNamespace(procgpgkey=lambda raw: raw)
        yum = SimpleNamespace(misc=misc)
        self.modules = {"rpm": SimpleNamespace(TransactionSet=Transaction), "dnf": SimpleNamespace(crypto=crypto, yum=yum),
                        "dnf.crypto": crypto, "dnf.yum": yum, "dnf.yum.misc": misc}
        self.setup = setup


def request_for(signers, packages):
    return dict(policy="ceph-package-transaction-v1", requirements={"cephPackages": True}, platform=dict(os="rhel", release="9.8"),
                versions={"ceph": "20.2.1", "ansible": "5.0.3", "license": "latest"},
                signers={role: [{"name": role + "-" + str(index), "keyData": block} for index, block in enumerate(blocks)]
                         for role, blocks in signers.items()},
                plan=dict(solver="dnf4", packages=[dict(signer=role, source=dict(id=identifier)) for identifier, role in packages]))


class DeclaredSignerRoles(unittest.TestCase):
    def verify(self, request, payloads):
        native = FakeNative(self)
        with tempfile.TemporaryDirectory() as directory, patch.object(native_resolution, "setup_dnf4", side_effect=native.setup), \
                patch.dict("sys.modules", native.modules):
            native_signatures.verify(request, directory, payloads)
        return native

    def test_each_role_verifies_with_only_its_declared_keys(self):
        ceph, platform = throwaway_block("ceph"), throwaway_block("platform")
        request = request_for({"ceph": [ceph], "platform": [platform]}, [("cephadm", "ceph"), ("openssl", "platform")])
        signed = {"cephadm": "signed-by:" + fingerprints(ceph)[0].lower(), "openssl": "signed-by:" + fingerprints(platform)[0].lower()}
        native = self.verify(request, signed)
        self.assertEqual(native.imported, [fingerprints(ceph)[0].lower(), fingerprints(platform)[0].lower()])
        self.assertEqual(len(set(native.roots)), 2)
        self.assertEqual(native.closed, [True, True])
        for package, key in (("cephadm", fingerprints(platform)[0]), ("openssl", fingerprints(ceph)[0]),
                             ("cephadm", fingerprints(throwaway_block("undeclared"))[0])):
            with self.subTest(package=package), self.assertRaises(ValueError) as refused:
                self.verify(request, dict(signed, **{package: "signed-by:" + key.lower()}))
            self.assertEqual(str(refused.exception), "native approved publisher signature")

    def test_any_key_a_declared_block_holds_verifies_its_role(self):
        pair = throwaway_block("rotated", keys=2)
        request = request_for({"ceph": [throwaway_block("first"), pair], "platform": [throwaway_block("platform")]}, [("cephadm", "ceph")])
        native = self.verify(request, {"cephadm": "signed-by:" + fingerprints(pair)[1].lower()})
        self.assertEqual(len(native.imported), 3)

    def test_a_role_without_a_declared_signer_refuses_before_any_key_import(self):
        packages = [("cephadm", "ceph"), ("openssl", "platform")]
        for signers in ({"ceph": [throwaway_block("ceph")]}, {"ceph": [throwaway_block("ceph")], "platform": []}):
            request = request_for(signers, packages)
            native = FakeNative(self)
            with self.subTest(signers=sorted(signers)), tempfile.TemporaryDirectory() as directory, \
                    patch.object(native_resolution, "setup_dnf4", side_effect=native.setup), patch.dict("sys.modules", native.modules), \
                    self.assertRaises(native_signatures.UndeclaredSigner) as refused:
                native_signatures.verify(request, directory, {"cephadm": "signed-by:x", "openssl": "signed-by:y"})
            self.assertEqual(refused.exception.role, "platform")
        request = request_for({}, packages)
        del request["signers"]
        with self.assertRaises(native_signatures.UndeclaredSigner):
            native_signatures.role_blocks(request, "ceph")

    def test_malformed_or_duplicate_declarations_refuse(self):
        block = throwaway_block("ceph")
        for declared in ([{"name": "a", "keyData": "not a key"}], [{"name": "a", "keyData": block}, {"name": "a", "keyData": block}],
                         [{"name": "a", "keyData": block, "extra": True}], [{"name": "s" + str(index), "keyData": block} for index in range(9)]):
            with self.subTest(declared=len(declared)), self.assertRaises(ValueError):
                native_signatures.role_blocks({"signers": {"ceph": declared}}, "ceph")

    def test_a_block_holding_no_key_refuses(self):
        native = FakeNative(self)
        empty = ARMOR.format("")
        with patch.dict("sys.modules", native.modules), self.assertRaises(ValueError) as refused:
            native_signatures.declared_keys({"signers": {"ceph": [{"name": "a", "keyData": empty}]}}, "ceph")
        self.assertEqual(str(refused.exception), "native publisher key ceph")

    def test_the_host_imports_every_declared_key_of_the_roles_its_plan_names(self):
        ceph, platform = throwaway_block("ceph", keys=2), throwaway_block("platform")
        request = request_for({"ceph": [ceph], "platform": [platform]}, [("cephadm", "ceph"), ("openssl", "platform")])
        native = FakeNative(self)
        with patch.dict("sys.modules", native.modules), patch("os.geteuid", return_value=0):
            native_signatures.import_ceph_keys(request)
        self.assertEqual(native.host, sorted(value.lower() for value in fingerprints(ceph)) + [fingerprints(platform)[0].lower()])

    def test_only_a_dnf4_plan_is_verified(self):
        request = dict(plan=dict(solver="dnf5", packages=[]))
        with self.assertRaises(ValueError) as refused:
            native_signatures.verify(request, "/scratch", {})
        self.assertEqual(str(refused.exception), "native publisher solver")

    def test_no_publisher_key_or_fingerprint_is_embedded(self):
        utils = Path(native_signatures.__file__).parent
        for name in ("native_signatures.py", "native_resolution.py", "ceph_package_sources.py", "ceph_crypto_policy.py", "ceph_packages.py"):
            source = (utils / name).read_text(encoding="utf-8")
            with self.subTest(module=name):
                self.assertIsNone(re.search(r"\b[0-9a-fA-F]{40}\b", source))
                self.assertNotIn("/etc/pki/rpm-gpg", source)
                self.assertNotIn("RPM-GPG-KEY", source)


if __name__ == "__main__":
    unittest.main()
