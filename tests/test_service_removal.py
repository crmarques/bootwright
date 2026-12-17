"""Interrupt hosted service removal without running systemd or Podman."""

import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import (
    infra_service as service, owned_service_directory as directory, service_claims as claims,
)


class Removal(unittest.TestCase):
    def setUp(self):
        self.claim = claims.Claim(
            "ctx-" + "1" * 32, "op-" + "2" * 32, "lab", "bootwright-lab-ntp-time",
            "/var/lib/bootwright-hosted/lab/services/ntp/time", "0.0.0.0", (123,),
        )

    def test_interrupted_directory(self):
        with tempfile.TemporaryDirectory() as root:
            parent = os.open(root, os.O_RDONLY | os.O_DIRECTORY)
            self.addCleanup(os.close, parent)
            owner = os.geteuid()
            self.assertTrue(directory.publish(parent, "time", self.claim, owner))
            original = Path(root, "time")
            outside = Path(root, "unrelated")
            outside.mkdir()
            data = outside / "private"
            data.write_bytes(b"preserved")
            (original / "link").symlink_to(outside, target_is_directory=True)
            with patch.object(directory, "remove_entries", side_effect=InterruptedError):
                with self.assertRaises(InterruptedError):
                    directory.retire(parent, "time", self.claim, owner)
            stage, record = (Path(root, item) for item in directory.removal_names(self.claim))
            self.assertTrue(stage.is_dir() and record.is_file())
            original.mkdir()
            replacement = original / "replacement"
            replacement.write_bytes(b"new owner")
            self.assertFalse(directory.proved(parent, "time", self.claim, owner))
            self.assertTrue(directory.retire(parent, "time", self.claim, owner))
            self.assertFalse(stage.exists() or record.exists())
            self.assertEqual(data.read_bytes(), b"preserved")
            self.assertEqual(replacement.read_bytes(), b"new owner")
            with self.assertRaises(claims.Refused):
                directory.retire(parent, "time", self.claim, owner)

    def test_replaced_unit_and_listener(self):
        with (
            patch.object(claims, "read", return_value=[self.claim]),
            patch.object(service, "content_root_owner", return_value=None),
            patch.object(service, "quadlet_file_owner", return_value=None) as definition,
            patch.object(service, "container_owner", return_value=None),
            patch.object(service, "firewall_owner", return_value=None) as firewall,
            patch.object(service, "named_unit", return_value=False),
            patch.object(service, "quadlet_overrides", return_value=False),
        ):
            def prove(occupied=False):
                def table(path):
                    lines = ["sl local_address rem_address st"]
                    if occupied and path.endswith("/udp"):
                        lines.append("0: 00000000:007B 00000000:0000 07")
                    return lines
                return service.prove_ownership(None, 1, self.claim, ("udp",), table)

            self.assertEqual(prove(), (True, False))
            with self.assertRaises(claims.Refused):
                prove(occupied=True)
            definition.side_effect = (False, None)
            with self.assertRaises(claims.Refused):
                prove()
            definition.side_effect = None
            # Proves: SERVICES-13
            firewall.return_value = True
            self.assertEqual(prove(), (True, True))
            firewall.return_value = False
            with self.assertRaises(claims.Refused):
                prove()

    def test_absence_requires_all_components(self):
        with (
            patch.object(service.hosted_area, "prove"),
            patch.object(service, "has_path", return_value=False) as paths,
            patch.object(service, "named_unit", return_value=False) as unit,
            patch.object(service, "pending_removal", return_value=False) as pending,
            patch.object(service, "quadlet_overrides", return_value=False) as overrides,
            patch.object(service, "podman", return_value=(1, "")) as container,
            patch.object(service.host_sockets, "foreign_sockets", return_value=[]) as listeners,
            patch.object(service, "firewall_owner", return_value=None) as firewall,
        ):
            def absent():
                return service.footprint_absent(None, self.claim, ("udp",))
            self.assertTrue(absent())
            for part in (paths, unit, pending, overrides, listeners):
                part.return_value = True
                self.assertFalse(absent())
                part.return_value = False
            # Proves: SERVICES-18
            for present in (True, False):
                firewall.return_value = present
                self.assertFalse(absent())
            firewall.return_value = None
            container.return_value = (0, "")
            self.assertFalse(absent())
            container.return_value = (125, "")
            with self.assertRaises(service.Unanswered):
                absent()


if __name__ == "__main__":
    unittest.main()
