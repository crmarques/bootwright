"""The proof that a system is as declared, and the network that is taken back.

Proves: RHEL-13, OS-6, OS-18, OS-45, OS-96
"""

import json
import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from running import Case

from MachineOS import main
from bootwright import network
from lib import system


class Proof(Case):
    def test_proof(self):
        """Each thing that is not as declared leaves the system without the mark, and is named."""
        call = self.call
        want = []

        class Host:
            name = "store-01"

            def program(self, function, arguments):
                want.append(arguments["want"])
        main.prove_settings(call, Host(), main.machine_os(call), network.document(call, "store-01"), ["192.0.2.128/25"], ["extras-9"])
        self.machine.write("repositories", "baseos-9\nextras-9")
        self.machine.write("rules.active", "\n".join(system.accepting(["192.0.2.128/25"]) + [system.REJECT]))
        host = main.login(call)
        self.assertEqual([], host.program(system.differences, {"want": want[0]}))
        running = json.loads((self.folder / "running").read_text())
        running["interfaces"][0]["mtu"] = 1500
        running["interfaces"][3]["ipv4"]["address"] = []
        running["routes"]["config"] = []
        cases = {
            "name": ("localhost", ["the host name"]), "selinux": ("Permissive", ["SELinux is `Permissive`"]), "fips": ("0", ["`fips`"]),
            "running": (json.dumps(running), ["`eno1` has mtu `1500` instead of `9000`", "`bond0.20` lacks the address 192.0.2.10/24", "the route to 0.0.0.0/0"]),
            "below": ("sdb", ["does not run from the disk"]), "luks": ("", ["the TPM does not open"]), "rules.active": (b"", ['source address="192.0.2.128/25"', "reject"]),
            "enabled": ("sshd\nkdump", ["`podman.socket` is not enabled", "`kdump` is not disabled"]), "repositories": ("baseos-9", ["`extras-9`"]),
            "etc/chrony.conf": ("pool 2.example.com", ["time servers"]), "etc/locale.conf": ("LANG=C.UTF-8", ["`language`", "`formats`"]),
            "etc/vconsole.conf": ("KEYMAP=de", ["`keyboard`"]), "etc/os-release": ("VERSION_ID=9.9", ["`version`"]), "active": ("none", ["`firewall`"]),
            "etc/rhsm/rhsm.conf": ("hostname = other.example.com", ["`satellite`"])}
        for name, (content, texts) in cases.items():
            old = (self.folder / name).read_bytes()
            self.machine.write(name, content)
            found = "; ".join(host.program(system.differences, {"want": want[0]}))
            for text in texts:
                self.assertIn(text, found, name)
            (self.folder / name).write_bytes(old)
        wrong = host.program(system.differences, {"want": {**want[0], "organization": "Another", "packages": ["podman", "gcc", "@development"]}})
        self.assertEqual(["the package `gcc` is missing", "the package `@development` is missing", "the system is registered in another organization"], wrong)

    def test_not_proved(self):
        self.machine.write("selinux", "Permissive")
        self.assertIn("SELinux is `Permissive`", self.fails("os.not-proved", main.create, self.call).message)
        self.assertIsNone(self.mark())

    def test_network_that_does_not_work(self):
        text = (self.folder / "rhel.sh").read_text()
        (self.folder / "rhel.sh").write_text(text.replace("printf '1\\n2\\n3\\n' >", "seq 1 5000 >"))
        until, main.waiting.until = main.waiting.until, lambda *a, **o: until(*a, **{**o, "limit": 1})
        self.assertIn("goes back", self.fails("calls.time-limit", main.create, self.call).message)
        self.assertEqual([], self.said("subscription-manager")[1:])
        self.assertIsNone(self.mark())


if __name__ == "__main__":
    unittest.main()
