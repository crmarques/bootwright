"""`create` on a running system: the order of its effects, and what stands after one that failed.

Proves: RHEL-5, RHEL-12, RHEL-58, RHEL-67, RHEL-69, RHEL-78, RHEL-79, RHEL-80, OS-9, OS-18, OS-31, OS-37
Proves: OS-94, OS-95, OS-96, SAFETY-2, RHEL-74, RHEL-83, DISKS-16
"""

import json
import pathlib
import re
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from running import ROOT, Case
from support import MACS, UUID, key

from MachineOS import main


class Create(Case):
    # Proves: RHEL-12, RHEL-58, RHEL-79, RHEL-80, OS-37, OS-95, CALLS-30
    def test_order_and_result(self):
        self.machine.write("rules", 'rule priority="-200" family="ipv4" source address="203.0.113.9" service name="ssh" accept\n'
                                    'rule service name="http" accept')
        # What an add-on of the installer and a package of the update can leave.
        self.machine.write("enabled", "sshd\nkdump")
        self.assertEqual({"hostKey": key("host")}, main.create(self.call))
        self.assertEqual([], self.call.notes)
        self.assertEqual(self.call.mark, self.mark())
        self.assertEqual({"installed": key("host")}, json.loads((self.folder / "boot/bootwright-owner.json").read_text()))
        order = [" ".join(line.split()[:3]) for line in self.said("nmstatectl", "subscription-manager", "firewall-cmd", "dnf", "systemctl")
                 if not re.search("systemctl (stop|reset|is-)|--(list|add|remove)|identity|dnf --cacheonly", line)]
        self.assertEqual(["nmstatectl rollback", "nmstatectl apply --no-commit", "nmstatectl commit /org/freedesktop/NetworkManager/Checkpoint/7",
                          "subscription-manager config --server.proxy_scheme=http", "subscription-manager refresh",
                          "subscription-manager repos --enable=extras-9", "firewall-cmd --reload", "subscription-manager release --set=9.8",
                          "dnf -y upgrade", "systemctl enable sshd", "systemctl disable kdump", "systemctl --no-block reboot"], order)
        self.assertEqual({"sshd", "podman.socket"}, set((self.folder / "enabled").read_text().split()))
        rule = 'rule priority="-200" family="ipv4" source address="%s" service name="ssh" accept'
        self.assertEqual({rule % "192.0.2.9", rule % "192.0.2.128/25", rule % "198.51.100.7", 'rule service name="http" accept',
                          'rule priority="-100" service name="ssh" reject'}, set((self.folder / "rules.active").read_text().splitlines()))
        self.assertNotIn("Example_Org", self.log.getvalue())
        self.assertEqual([], list((self.folder / "run/bootwright-work").iterdir()))

    def test_a_disabled_unit_that_does_not_exist(self):
        main.create(self.call)
        self.assertEqual(self.call.mark, self.mark())
        self.assertEqual([], [line for line in self.said("systemctl") if line.startswith("systemctl disable")])

    def test_another_system(self):
        (self.folder / "another-key").touch()
        self.fails("calls.host-key", main.create, self.call)
        (self.folder / "another-key").unlink()
        for change, code in ((("sys/class/dmi/id/product_uuid", "another"), "safety.identity"), (("sys/class/net/eno1/address", "02:00:00:00:00:77"), "safety.identity"),
                             (("etc/bootwright/owner.json", '{"owner": "fedcba9876543210/Machine/store-01"}'), "safety.foreign"),
                             (("etc/os-release", "VERSION_ID=9.9"), "rhel.release-differs")):
            old = (self.folder / change[0]).read_text() if (self.folder / change[0]).exists() else None
            self.machine.write(*change)
            failure = self.fails(code, main.create, self.call)
            self.assertEqual([], self.said("nmstatectl", "firewall-cmd", "dnf"))
            if code == "rhel.release-differs":
                for text in ("9.9", "9.8", "`Library/rhel-9-view`"):
                    self.assertIn(text, failure.message)
            (self.folder / change[0]).unlink()
            if old is not None:
                self.machine.write(change[0], old.strip())
        self.fails("safety.identity", main.create, self.made_call("create", record={"rootDisk": ROOT}))

    def test_an_end_between_the_two_marks(self):
        """The disk is no longer one of an earlier try, and the system is not complete yet. It can still be removed."""
        for after in ("create", "remove"):
            with self.subTest(after):
                self.setUp()
                file = self.folder / "boot/bootwright-owner.json"
                before = file.stat()
                self.machine.write("etc/bootwright", "")  # a file, so nothing can be written below it
                self.fails("build.failed", main.create, self.call)
                self.assertEqual({"installed": key("host")}, json.loads(file.read_text()))
                # The same blocks: the file is the same one, with the same size.
                self.assertEqual((before.st_ino, before.st_size), (file.stat().st_ino, file.stat().st_size))
                self.assertEqual("partial", main.read(self.made_call("read")).name)
                (self.folder / "etc/bootwright").unlink()
                if after == "create":
                    main.create(self.made_call("create"))
                    self.assertEqual("present", main.read(self.made_call("read")).name)
                else:
                    main.remove(self.made_call("remove"))
                    self.assertEqual(([], []), (self.machine.signed("sda"), self.machine.signed("sda1")))
                self.assertEqual({"installed": key("host")}, json.loads(file.read_text()))

    def test_no_mark_of_the_installer(self):
        (self.folder / "boot/bootwright-owner.json").unlink()
        self.assertIn("/boot/bootwright-owner.json", self.fails("os.not-proved", main.create, self.call).message)
        self.assertIsNone(self.mark())

    def test_no_proved_root_disk(self):
        """Without it, `remove` could never clear anything on this machine."""
        record = {"nativeID": UUID, "macAddresses": sorted(MACS.values())}
        self.fails("os.not-proved", main.create, self.made_call("create", record=record))
        self.assertIsNone(self.mark())
        self.assertEqual([], self.said("nmstatectl", "subscription-manager", "firewall-cmd", "dnf", "systemctl"))

    def test_an_effect_that_fails_and_the_next_try(self):
        for name in ("nmstatectl", "dnf"):
            with self.subTest(name):
                self.machine.write("fail/" + name, "")
                self.fails("build.failed", main.create, self.made_call("create"))
                self.assertIsNone(self.mark())
                (self.folder / "fail" / name).unlink()
        self.machine.write("releases", "Available Releases\n9")
        (self.folder / "lost").touch()  # the connection breaks when the system goes down
        # The update of the former try still works. It is waited for, and not started twice.
        updates = len(self.said("dnf"))
        unit = self.call.host("store-01").unit("update").name
        self.machine.write("units/" + unit, "running")
        self.machine.write("run/bootwright-work/%s/request.json" % unit, "{}")
        self.machine.write("late", '{"value": null}')
        # Its network goes back by itself, so this unit is ended and started again.
        self.machine.write("units/" + self.call.host("store-01").unit("network").name, "running")
        again = self.made_call("create")
        main.create(again)
        self.assertEqual(["9.8"], [re.search(r"release (\S+)", note["message"])[1] for note in again.notes])
        self.assertEqual(self.call.mark, self.mark())
        # Another start proves that nothing of before works. So nobody waits for that.
        self.assertFalse((self.folder / "cut").exists())
        self.assertEqual([], [step for step in again.steps if "No answer" in step])
        self.assertEqual(updates, len([line for line in self.said("dnf") if "upgrade" in line]))
        self.assertEqual(1, sum("release --unset" in line for line in self.said("subscription-manager")))
        rules = (self.folder / "rules").read_text().splitlines()
        self.assertEqual(sorted(set(rules)), sorted(rules))


if __name__ == "__main__":
    unittest.main()
