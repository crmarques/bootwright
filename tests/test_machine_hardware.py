"""Exercise the read-only hardware identity of a provided Machine's host offline."""

from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.action import machine_hardware_protocol as protocol  # noqa: E402
from ansible_collections.bootwright.core.plugins.module_utils import machine_hardware as hardware  # noqa: E402

DIGEST = "a" * 64


def interface(**fields):
    base = {"type": hardware.ARPHRD_ETHER, "device": True, "virtualFunction": False, "usb": False, "assignType": 0,
            "address": "00:00:5e:00:53:01\n", "permanent": None}
    base.update(fields)
    return base


# Proves: SAFETY-58.
class Identity(unittest.TestCase):
    def test_only_permanent_device_addresses(self):
        found = hardware.addresses([
            interface(),
            interface(address="00:00:5e:00:53:01\n"),
            interface(assignType=3, address="02:00:5e:00:53:02\n", permanent=bytes.fromhex("00005e005303")),
            interface(assignType=3, address="02:00:5e:00:53:04\n"),
            interface(device=False, address="00:00:5e:00:53:05\n"),
            interface(virtualFunction=True, address="00:00:5e:00:53:06\n"),
            interface(usb=True, address="00:00:5e:00:53:07\n"),
            interface(type=772, address="00:00:00:00:00:00\n"),
        ])
        self.assertEqual(found, ["00:00:5e:00:53:01", "00:00:5e:00:53:03"])

    def test_system_uuid(self):
        with tempfile.TemporaryDirectory() as scratch:
            path = Path(scratch) / "product_uuid"
            self.assertIsNone(hardware.system_uuid(str(path)))
            path.write_text("4C4C4544-0042-3510-8048-B2C04F333232\n", encoding="ascii")
            self.assertEqual(hardware.system_uuid(str(path)), "4c4c4544-0042-3510-8048-b2c04f333232")
            for unset in sorted(hardware.UNSET_UUIDS) + ["not-a-uuid"]:
                path.write_text(unset + "\n", encoding="ascii")
                self.assertIsNone(hardware.system_uuid(str(path)), unset)

    def test_evidence(self):
        evidence, failure = protocol.completion({"digest": DIGEST, "addresses": ["00:00:5e:00:53:02", "00:00:5e:00:53:01"],
                                                 "uuid": "4c4c4544-0042-3510-8048-b2c04f333232"})
        self.assertIsNone(failure)
        self.assertEqual(evidence, {"addresses": ["00:00:5e:00:53:01", "00:00:5e:00:53:02"], "postcondition": True,
                                    "uuid": "4c4c4544-0042-3510-8048-b2c04f333232", "request": DIGEST,
                                    "version": "machine-hardware-evidence-v1"})
        evidence, failure = protocol.completion({"digest": DIGEST, "addresses": [], "uuid": ""})
        self.assertIsNone(evidence)
        self.assertIn("not claimed", failure)
        for bad in ({"addresses": ["00:00:5E:00:53:01"]}, {"addresses": ["00:00:5e:00:53:01"], "uuid": "UPPER"}):
            with self.assertRaises(ValueError):
                protocol.completion(dict(bad, digest=DIGEST))


if __name__ == "__main__":
    unittest.main()
