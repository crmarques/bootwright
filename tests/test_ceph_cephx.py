"""Exercise the CephX key type proof with synthetic keys."""

import base64
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import ceph_native, ceph_native_validate


def key(kind, length):
    raw = kind.to_bytes(2, "little") + bytes(8) + length.to_bytes(2, "little") + b"\x01" * length
    return base64.b64encode(raw).decode("ascii")


class CephXKeyType(unittest.TestCase):
    declared = {"security": {"fips": True, "cephxKeyType": "aes256k"}}
    undeclared = {"security": {"fips": True}}

    def test_declared_type_two_key_proves(self):
        # Proves: CEPH-82
        ceph_native.prove_cephx_key(self.declared, key(2, 32))

    def test_declared_type_refuses_an_aes_key(self):
        # Proves: CEPH-82
        with self.assertRaises(ceph_native.NativeFailure) as caught:
            ceph_native.prove_cephx_key(self.declared, key(1, 16))
        self.assertEqual(caught.exception.args[0], "cephx-policy")

    def test_declared_type_refuses_a_short_secret_and_garbage(self):
        # Proves: CEPH-82
        for value in (key(2, 16), "not base64!", None, 5):
            with self.assertRaises(ceph_native.NativeFailure):
                ceph_native.prove_cephx_key(self.declared, value)

    def test_no_declaration_proves_nothing(self):
        # Proves: CEPH-82
        ceph_native.prove_cephx_key(self.undeclared, key(1, 16))

    def test_request_admits_only_aes256k(self):
        # Proves: CEPH-81
        for security, admitted in (({"fips": True, "cephxKeyType": "aes256k"}, True), ({"fips": True, "cephxKeyType": "aes"}, False)):
            request = {"version": "ceph-core-v1", "security": security}
            try:
                ceph_native_validate.scope_checks(request)
            except ceph_native.Refusal:
                self.assertFalse(admitted)
            except KeyError:
                self.assertTrue(admitted)


if __name__ == "__main__":
    unittest.main()
