"""Exercise the frozen Ceph package transaction request per host with synthetic scope."""

from pathlib import Path
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import ceph_native, ceph_packages, native_resolution

PLATFORM = {"os": "rhel", "version": "9.4", "architecture": "x86_64"}


def request(*services):
    return {"cephadm": {"packageVersion": "1-1"}, "ansiblePackageVersion": "2-1", "packages": {"signers": []},
            "hosts": [{"name": "ceph-a"}, {"name": "ceph-b"}], "services": list(services)}


def osd(hosts, **spec):
    return {"service_type": "osd", "service_id": "data", "placement": {"hosts": hosts}, "spec": spec}


class EncryptedOSDTransaction(unittest.TestCase):
    def transaction(self, scope, host):
        with mock.patch.object(ceph_packages, "actual_platform", return_value=PLATFORM):
            return ceph_packages.transaction_request(scope, host)

    def roots(self, grant):
        return {name for key, name, _requested in native_resolution.selected_roots(grant) if key == "preflight"}

    # Proves: CEPH-79
    def test_encrypted_osd_host_freezes_cryptsetup(self):
        grant = self.transaction(request(osd(["ceph-a"], encrypted=True)), "ceph-a")
        self.assertEqual(grant["versions"]["encryptedOSD"], "latest")
        self.assertIn("cryptsetup", self.roots(grant))

    # Proves: CEPH-79
    def test_host_without_encrypted_osd_freezes_no_cryptsetup(self):
        scope = request(osd(["ceph-a"], encrypted=True), osd(["ceph-b"], encrypted=False))
        for host in ("ceph-b",):
            grant = self.transaction(scope, host)
            self.assertNotIn("encryptedOSD", grant["versions"])
            self.assertNotIn("cryptsetup", self.roots(grant))
        grant = self.transaction(request(osd(["ceph-a"])), "ceph-a")
        self.assertNotIn("cryptsetup", self.roots(grant))

    # Proves: CEPH-79
    def test_unknown_version_key_is_refused(self):
        grant = self.transaction(request(), "ceph-a")
        grant["versions"]["cryptsetup"] = "latest"
        with self.assertRaises(ValueError):
            native_resolution.selected_roots(grant)

    # Proves: CEPH-79
    def test_decision_without_the_cryptsetup_root_is_refused(self):
        grant = self.transaction(request(osd(["ceph-a"], encrypted=True)), "ceph-a")
        roots = [{"key": key, "package": {"name": name}, "requested": requested}
                 for key, name, requested in native_resolution.selected_roots(grant) if name != "cryptsetup"]
        plan = {"platform": grant["platform"], "requirements": grant["requirements"], "requests": grant["versions"],
                "solver": "dnf4", "roots": roots, "actions": []}
        binding = "b" * 64
        record = {"version": "ceph-package-decision-v1", "binding": binding, "plan": plan}
        with mock.patch.object(native_resolution, "validate_plan", return_value=plan):
            with self.assertRaises(ceph_native.Refusal) as caught:
                ceph_packages.validate_decision(record, binding, grant)
        self.assertEqual(str(caught.exception.args[0]) if caught.exception.args else "", "package-journal")


if __name__ == "__main__":
    unittest.main()
