"""`read` and `remove` on a running system.

Proves: RHEL-81, OS-50, OS-94, OS-97, OS-98, OS-99, SAFETY-1, SAFETY-2, SAFETY-3, DISKS-13, MACHINES-100
"""

import json
import pathlib
import re
import sys
import unittest
import unittest.mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from running import ROOT, Case
from support import MACS, MIB, UUID, key, machine, objects

from MachineOS import main
from bootwright import ssh
from bootwright.call import NoAnswer, Stopped


class Read(Case):
    def read(self, **fields):
        return main.read(self.made_call("read", **fields))

    def test_answers(self):
        self.assertEqual("absent", self.read(host_key=False, record={}).name)
        self.assertEqual("partial", self.read().name)
        self.machine.write("etc/bootwright/owner.json", json.dumps({"owner": self.call.mark}))
        found = self.read()
        self.assertEqual("present", found.name)
        self.assertEqual({
            "MachineOS.spec.version": "9.8", "MachineOS.spec.localization.language": "en_US.UTF-8", "MachineOS.spec.localization.formats": "pt_BR.UTF-8",
            "MachineOS.spec.localization.keyboard": "us", "MachineOS.spec.localization.timezone": "Etc/UTC", "MachineOS.spec.security.fips.enabled": True,
            "MachineOS.spec.security.firewall.enabled": True, "MachineOS.spec.config.subscription.satellite.hostname": "satellite.example.com"},
            found.outputs["declared"])
        descriptor = (pathlib.Path(main.__file__).parent / "implementation.yaml").read_text().split("reads:")[1].split("limits:")[0]
        self.assertEqual(set(re.findall(r"- (\S+)", descriptor)), set(found.outputs["declared"]))
        self.machine.write("etc/bootwright/owner.json", '{"owner": "fedcba9876543210/Machine/store-01"}')
        self.assertEqual("foreign", self.read().name)
        (self.folder / "another-key").touch()
        found = self.read()
        self.assertEqual("foreign", found.name)
        for text in ("shows another SSH host key", "an earlier try", "`bootwright machine power --name store-01 --off`"):
            self.assertIn(text, found.reason)

    def fresh(self, **changes):
        """What `read` gives, below the `spec`, on a fresh host of the smallest input with these changes. The machine gets its
        settings from the answers of the installer. RHEL turns its firewall on when they say nothing about it."""
        self.objects = objects(**changes)
        system = self.objects["MachineOS/rhel-9"]["spec"]
        for name in ("localization", "security", "services", "packages", "ntp"):
            if name not in changes:
                del system[name]
        call = self.made_call("media", objects=self.objects)
        call.inputs.update(nativeID=UUID, baseURL="https://192.0.2.9:8443/random", trustBundle="")
        spec = main.machine_os(call)
        data = main.kickstart.installer_data(call, spec, key("host"), [])
        text = main.kickstart.kickstart(spec, data, "a key", [], "")
        self.machine.write("etc/bootwright/owner.json", json.dumps({"owner": self.call.mark}))
        self.machine.write("etc/locale.conf", main.kickstart.installer.locale(data))
        self.machine.write("etc/vconsole.conf", "KEYMAP=" + re.search('^keyboard --vckeymap=(".*")$', text, re.M)[1])
        self.zone(re.search('^timezone "(.*)" --utc$', text, re.M)[1])
        self.machine.write("fips", "1" if "fips=1" in main.kickstart.start_options(spec) else "0")
        off = "firewall --disabled" in text or re.search("^services .*--disabled=.*firewalld", text, re.M)
        self.machine.write("active", "" if off else "firewalld")
        return self.declared()

    def zone(self, name):
        (self.folder / "etc/localtime").unlink()
        (self.folder / "etc/localtime").symlink_to("../usr/share/zoneinfo/" + name)

    def declared(self):
        """Without the two fields that every input has."""
        found = {path[len("MachineOS.spec."):]: value for path, value in self.read(objects=self.objects).outputs["declared"].items()}
        self.assertEqual(("9.8", "satellite.example.com"), (found.pop("version"), found.pop("config.subscription.satellite.hostname")))
        return found

    # Proves: CALLS-4
    def test_a_fresh_host_has_nothing_that_its_input_leaves_out(self):
        self.assertEqual({}, self.fresh())
        for changes, given in (
                ({"localization": {"language": "de_DE.UTF-8"}}, {"localization.language": "de_DE.UTF-8"}),
                ({"localization": {"formats": "pt_BR.UTF-8"}}, {"localization.formats": "pt_BR.UTF-8"}),
                ({"services": {"disabled": ["firewalld.service"]}}, {}),
                ({"security": {"firewall": {"enabled": True}, "fips": {"enabled": False}}}, {"security.firewall.enabled": True, "security.fips.enabled": False})):
            with self.subTest(changes):
                self.assertEqual(given, self.fresh(**changes))

    # Proves: CALLS-4
    def test_only_what_somebody_changed_on_a_fresh_host(self):
        self.fresh()
        self.zone("Europe/Berlin")
        self.machine.write("fips", "1")
        self.machine.write("active", "")
        self.assertEqual({"localization.timezone": "Europe/Berlin", "security.fips.enabled": True, "security.firewall.enabled": False}, self.declared())
        self.fresh()
        self.machine.write("etc/locale.conf", "LANG=fr_FR.UTF-8")  # the formats follow it
        self.assertEqual({"localization.language": "fr_FR.UTF-8"}, self.declared())
        self.machine.write("etc/locale.conf", "LANG=en_US.UTF-8\nLC_TIME=fr_FR.UTF-8")
        self.assertEqual({"localization.formats": "fr_FR.UTF-8"}, self.declared())

    def test_an_empty_host_key_of_the_core(self):
        """The core knows no host key for a machine that Bootwright installed."""
        self.machine.write("etc/bootwright/owner.json", json.dumps({"owner": self.call.mark}))
        call = self.made_call("read", host_key=False)
        call.hosts["store-01"]["hostKey"], call.record["hostKey"] = "", call.hosts["store-01"]["hostKey"]
        self.assertEqual("present", main.read(call).name)

    def test_no_answer_is_never_absent(self):
        (self.folder / "refused").touch()
        with self.assertRaises(ssh.Refused):
            self.read()
        (self.folder / "off").touch()
        with self.assertRaises(ssh.NotConnected):
            self.read()


class Remove(Case):
    def left(self):
        return {name for name in ("sda", "sda1", "sdb") if self.machine.signed(name)}

    def test_removal(self):
        main.remove(self.made_call("remove"))
        self.assertEqual({"sdb"}, self.left())
        self.assertIn("cryptsetup erase --batch-mode /dev/sda2", self.said("cryptsetup"))
        self.assertFalse((self.folder / "etc/pki/consumer/cert.pem").exists())
        self.assertTrue((self.folder / "off").exists())
        order = [" ".join(line.split()[:2]) for line in self.said("subscription-manager", "umount", "cryptsetup", "wipefs", "systemctl")
                 if not re.search("systemctl (stop|reset|is-)|identity|--no-act|isLuks", line)]
        self.assertEqual(["subscription-manager unregister", "umount /boot", "cryptsetup erase", "wipefs --all", "wipefs --all", "wipefs --all",
                          "systemctl --no-block"], order)

    def test_never_present_after_an_interruption(self):
        """The mark goes after the registration and before the disk, so what is left is a part of a system."""
        for moment in ("unregister", "clear", "leave"):
            with self.subTest(moment):
                self.setUp()
                self.machine.write("etc/bootwright/owner.json", json.dumps({"owner": self.call.mark}))
                read = lambda: main.read(self.made_call("read")).name  # noqa: E731
                self.assertEqual("present", read())
                if moment == "unregister":
                    (self.folder / "satellite-off").touch()
                    self.fails("rhel.unregister", main.remove, self.made_call("remove"))
                    self.assertEqual("present", read())  # it is still whole
                elif moment == "clear":
                    self.machine.write("fail/cryptsetup", "")
                    self.fails("build.failed", main.remove, self.made_call("remove"))
                    self.assertEqual(({"sda", "sda1", "sdb"}, "partial"), (self.left(), read()))
                else:
                    with unittest.mock.patch.object(main, "leave", side_effect=Stopped), self.assertRaises(Stopped):
                        main.remove(self.made_call("remove"))
                    self.assertEqual(({"sdb"}, "partial"), (self.left(), read()))

    def test_ports_that_do_not_count(self):
        self.machine.nic("eno1v0", "02:00:00:00:00:99", driver="iavf", of="eno1")
        self.machine.nic("ib0", "80:00:02:08:fe:80:00:00:00:00:00:00:00:02:c9:03:00:00:00:01", driver="mlx5_core", kind=32)
        main.remove(self.made_call("remove"))
        self.assertEqual({"sdb"}, self.left())

    def test_data_disks_that_still_hold_something(self):
        """The note names them, and they stay. One that is blank or gone needs no word."""
        self.machine.disk("sdc", "DATA2", size=32 * MIB)
        spec = machine()
        spec["hardware"]["dataDisks"] = [{"serialNumber": serial, "sizeBytes": 32 * MIB} for serial in ("DATA1", "DATA2", "DATA3")]
        call = self.made_call("remove", spec=spec)
        main.remove(call)
        self.assertEqual({"sdb"}, self.left())
        self.assertEqual([{"code": "destroy.not-cleared", "message": "The data disk `DATA1` (WWN none) of `store-01` was not cleared: it "
                           "holds the signature `swap` (sdb). An install takes it only when it is blank, or when `onInstall: overwrite` is "
                           "declared for it, which erases it."}], call.notes)

    def test_the_wrong_disk(self):
        for change in ("another disk", "another size"):
            record = {"nativeID": UUID, "macAddresses": sorted(MACS.values()), "rootDisk": ROOT}
            if change == "another disk":
                self.machine.write("below", "sdb")
            else:
                record["rootDisk"] = {**ROOT, "sizeBytes": 1}
            self.fails("safety.identity", main.remove, self.made_call("remove", record=record))
            self.machine.write("below", "sda")
        self.assertEqual({"sda", "sda1", "sdb"}, self.left())
        self.assertEqual([], self.said("cryptsetup") + [line for line in self.said("subscription-manager") if "unregister" in line])

    def test_no_root_disk_in_the_record(self):
        """The installer was heard no more after it began, but the system runs. The message must say the way out."""
        record = {"nativeID": UUID, "macAddresses": sorted(MACS.values())}
        message = self.fails("safety.identity", main.remove, self.made_call("remove", record=record)).message
        for text in ("the record does not name its root disk", "`bootwright machine power --name store-01 --off`", "run the command again"):
            self.assertIn(text, message)
        self.assertEqual({"sda", "sda1", "sdb"}, self.left())
        self.assertTrue((self.folder / "etc/pki/consumer/cert.pem").exists())

    def test_an_end_right_after_the_registration_is_gone(self):
        """The mark still stands then, and the core knows that a removal began. The next one ends well."""
        gone = "rm /etc/pki/consumer/cert.pem ;;"
        for name, then in (("killed", "rm /etc/pki/consumer/cert.pem; kill -9 $PPID ;;"),
                           ("forgotten", "rm /etc/pki/consumer/cert.pem; fail 'HTTP error (410 - Gone)' 70 ;;")):
            with self.subTest(name):
                self.setUp()
                self.machine.write("etc/bootwright/owner.json", json.dumps({"owner": self.call.mark}))
                tools = self.folder / "rhel.sh"
                text = tools.read_text()
                self.assertIn(gone, text)
                tools.write_text(text.replace(gone, then))
                if name == "killed":
                    self.fails("build.failed", main.remove, self.made_call("remove"))
                    self.assertFalse((self.folder / "etc/pki/consumer/cert.pem").exists())
                    self.assertEqual((self.call.mark, {"sda", "sda1", "sdb"}), (self.mark(), self.left()))
                main.remove(self.made_call("remove"))
                self.assertEqual((None, {"sdb"}), (self.mark(), self.left()))
                self.assertTrue((self.folder / "off").exists())

    def test_foreign(self):
        self.machine.write("etc/bootwright/owner.json", '{"owner": "fedcba9876543210/Machine/store-01"}')
        self.fails("safety.foreign", main.remove, self.made_call("remove"))
        self.assertEqual({"sda", "sda1", "sdb"}, self.left())

    def test_no_satellite_and_the_next_try(self):
        (self.folder / "satellite-off").touch()
        self.fails("rhel.unregister", main.remove, self.made_call("remove"))
        self.assertEqual({"sda", "sda1", "sdb"}, self.left())
        (self.folder / "satellite-off").unlink()
        (self.folder / "stays").touch()
        self.fails("rhel.unregister", main.remove, self.made_call("remove"))
        self.assertEqual({"sda", "sda1", "sdb"}, self.left())
        (self.folder / "stays").unlink()
        # It ends after the registration is gone, before the disk is cleared.
        self.machine.write("fail/cryptsetup", "")
        self.fails("build.failed", main.remove, self.made_call("remove"))
        self.assertEqual({"sda", "sda1", "sdb"}, self.left())
        (self.folder / "fail/cryptsetup").unlink()
        # And once more: the disk is clear, but the system never went off.
        for _ in range(2):
            main.remove(self.made_call("remove"))
            self.assertEqual({"sdb"}, self.left())
            (self.folder / "off").unlink()

    def test_no_answer_and_a_refused_login(self):
        """Both are `unknown` for the core, which then goes on without the system (OS-99). Only the text differs."""
        for state, text in (("off", "store-01 does not answer over SSH"), ("refused", "store-01 refuses the login")):
            with self.subTest(state):
                (self.folder / state).touch()
                for function in (main.read, main.remove):
                    with self.assertRaises(NoAnswer) as raised:
                        function(self.made_call(function.__name__))
                    self.assertEqual("safety.unknown", raised.exception.code)
                    self.assertIn(text, raised.exception.message)
                (self.folder / state).unlink()
        self.assertEqual({"sda", "sda1", "sdb"}, self.left())
        self.assertTrue((self.folder / "etc/pki/consumer/cert.pem").exists())

    def test_nothing_to_remove(self):
        main.remove(self.made_call("remove", host_key=False, record={}))
        self.assertEqual([], self.said("wipefs", "systemctl"))


if __name__ == "__main__":
    unittest.main()
